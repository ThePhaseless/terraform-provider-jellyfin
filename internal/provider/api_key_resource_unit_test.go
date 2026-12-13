// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

func apiKeyClient(t *testing.T, keys []client.APIKey) *client.Client {
	t.Helper()
	c, _ := apiKeyClientRecordingDeletes(t, keys)
	return c
}

// apiKeyClientRecordingDeletes serves keys and records the token of each
// DELETE /Auth/Keys/{token}; the returned func lists them.
func apiKeyClientRecordingDeletes(t *testing.T, keys []client.APIKey) (*client.Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch token, isDelete := strings.CutPrefix(r.URL.Path, "/Auth/Keys/"); {
		case r.Method == http.MethodGet && r.URL.Path == "/Auth/Keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": keys})
		case r.Method == http.MethodDelete && isDelete:
			mu.Lock()
			deleted = append(deleted, token)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return client.NewClient(srv.URL, "test-key"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(deleted)
	}
}

// apiKeyState builds the state or plan of APIKeyResource that holds m.
func apiKeyState(t *testing.T, r resource.Resource, m APIKeyResourceModel) tfsdk.State {
	t.Helper()
	s := schemaOf(r)
	state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}
	if d := state.Set(t.Context(), &m); d.HasError() {
		t.Fatal(d)
	}
	return state
}

func apiKeyModelOf(t *testing.T, state tfsdk.State) APIKeyResourceModel {
	t.Helper()
	var m APIKeyResourceModel
	if d := state.Get(t.Context(), &m); d.HasError() {
		t.Fatal(d)
	}
	return m
}

// hashedAPIKeyState is the state of a key whose token stays out of state.
func hashedAPIKeyState(token, appName string) APIKeyResourceModel {
	hash := accessTokenSHA256(token)
	return APIKeyResourceModel{
		ID:                types.StringValue("sha256:" + hash),
		AppName:           types.StringValue(appName),
		AccessToken:       types.StringNull(),
		StoreAccessToken:  types.BoolValue(false),
		AccessTokenSHA256: types.StringValue(hash),
	}
}

// oldAPIKeyState is the state 0.9.0 and earlier wrote: no flag, no hash.
func oldAPIKeyState(token, appName string) APIKeyResourceModel {
	return APIKeyResourceModel{
		ID:                types.StringValue(token),
		AppName:           types.StringValue(appName),
		AccessToken:       types.StringValue(token),
		StoreAccessToken:  types.BoolNull(),
		AccessTokenSHA256: types.StringNull(),
	}
}

var apiKeyUnitKeys = []client.APIKey{
	{AccessToken: "tok-sonarr", AppName: "Sonarr"},
	{AccessToken: "tok-east", AppName: "Grafana"},
	{AccessToken: "tok-west", AppName: "Grafana"},
}

func TestUnitAPIKeyReadFindsKeyByHash(t *testing.T) {
	t.Parallel()

	r := &APIKeyResource{}
	configure(t, r, apiKeyClient(t, apiKeyUnitKeys))
	state := hashedAPIKeyState("tok-west", "renamed")
	resp := resource.ReadResponse{State: apiKeyState(t, r, state)}
	r.Read(t.Context(), resource.ReadRequest{State: apiKeyState(t, r, state)}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}

	got := apiKeyModelOf(t, resp.State)
	want := hashedAPIKeyState("tok-west", "Grafana")
	if got != want {
		t.Errorf("Read() state = %+v, want %+v", got, want)
	}
}

func TestUnitAPIKeyReadUpgradesOldState(t *testing.T) {
	t.Parallel()

	r := &APIKeyResource{}
	configure(t, r, apiKeyClient(t, apiKeyUnitKeys))
	state := apiKeyState(t, r, oldAPIKeyState("tok-sonarr", "Sonarr"))
	resp := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}

	got := apiKeyModelOf(t, resp.State)
	want := APIKeyResourceModel{
		ID:                types.StringValue("tok-sonarr"),
		AppName:           types.StringValue("Sonarr"),
		AccessToken:       types.StringValue("tok-sonarr"),
		StoreAccessToken:  types.BoolValue(true),
		AccessTokenSHA256: types.StringValue(accessTokenSHA256("tok-sonarr")),
	}
	if got != want {
		t.Errorf("Read() state = %+v, want %+v", got, want)
	}
}

func TestUnitAPIKeyReadRemovesMissingKey(t *testing.T) {
	t.Parallel()

	r := &APIKeyResource{}
	configure(t, r, apiKeyClient(t, apiKeyUnitKeys))
	state := apiKeyState(t, r, hashedAPIKeyState("tok-gone", "Gone"))
	resp := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if !resp.State.Raw.IsNull() {
		t.Errorf("Read() kept the resource of a missing key in state: %v", resp.State.Raw)
	}
}

func TestUnitAPIKeyUpdateFlipsStoreAccessToken(t *testing.T) {
	t.Parallel()

	stored := APIKeyResourceModel{
		ID:                types.StringValue("tok-west"),
		AppName:           types.StringValue("Grafana"),
		AccessToken:       types.StringValue("tok-west"),
		StoreAccessToken:  types.BoolValue(true),
		AccessTokenSHA256: types.StringValue(accessTokenSHA256("tok-west")),
	}
	hashed := hashedAPIKeyState("tok-west", "Grafana")

	for name, tc := range map[string]struct{ from, to APIKeyResourceModel }{
		"true to false": {from: stored, to: hashed},
		"false to true": {from: hashed, to: stored},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := &APIKeyResource{}
			c, deleted := apiKeyClientRecordingDeletes(t, apiKeyUnitKeys)
			configure(t, r, c)
			// What the framework plans on a flip: the flag set, the token and id unknown.
			planned := tc.from
			planned.StoreAccessToken = tc.to.StoreAccessToken
			planned.AccessToken = types.StringUnknown()
			planned.ID = types.StringUnknown()
			plan := tfsdk.Plan(apiKeyState(t, r, planned))
			state := apiKeyState(t, r, tc.from)

			resp := resource.UpdateResponse{State: state}
			r.Update(t.Context(), resource.UpdateRequest{Plan: plan, State: state}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if got := apiKeyModelOf(t, resp.State); got != tc.to {
				t.Errorf("Update() state = %+v, want %+v", got, tc.to)
			}
			if d := deleted(); len(d) != 0 {
				t.Errorf("Update() deleted keys %v, want it to keep the key", d)
			}
		})
	}
}

func TestUnitAPIKeyUpdateFailsWhenKeyIsGone(t *testing.T) {
	t.Parallel()

	r := &APIKeyResource{}
	configure(t, r, apiKeyClient(t, apiKeyUnitKeys))
	gone := hashedAPIKeyState("tok-gone", "Gone")
	planned := gone
	planned.StoreAccessToken = types.BoolValue(true)
	planned.AccessToken = types.StringUnknown()
	planned.ID = types.StringUnknown()
	state := apiKeyState(t, r, gone)

	resp := resource.UpdateResponse{State: state}
	r.Update(t.Context(), resource.UpdateRequest{Plan: tfsdk.Plan(apiKeyState(t, r, planned)), State: state}, &resp)
	if len(resp.Diagnostics.Errors()) != 1 {
		t.Fatalf("Update() = %v, want one error", resp.Diagnostics)
	}
	for _, k := range apiKeyUnitKeys {
		if strings.Contains(resp.Diagnostics.Errors()[0].Detail(), k.AccessToken) {
			t.Errorf("error %q holds the access token %s", resp.Diagnostics.Errors()[0].Detail(), k.AccessToken)
		}
	}
}

func TestUnitAPIKeyDeleteFindsKeyByHash(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		state APIKeyResourceModel
		want  []string
	}{
		"token out of state": {state: hashedAPIKeyState("tok-west", "Grafana"), want: []string{"tok-west"}},
		"old state":          {state: oldAPIKeyState("tok-east", "Grafana"), want: []string{"tok-east"}},
		"key already gone":   {state: hashedAPIKeyState("tok-gone", "Gone")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := &APIKeyResource{}
			c, deleted := apiKeyClientRecordingDeletes(t, apiKeyUnitKeys)
			configure(t, r, c)
			var resp resource.DeleteResponse
			r.Delete(t.Context(), resource.DeleteRequest{State: apiKeyState(t, r, tc.state)}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if got := deleted(); !slices.Equal(got, tc.want) {
				t.Errorf("Delete() deleted %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAPIKeyImportState(t *testing.T) {
	t.Parallel()

	keys := apiKeyUnitKeys
	westID := "sha256:" + accessTokenSHA256("tok-west")
	tests := map[string]struct {
		importID  string
		wantToken string
		wantName  string
		wantError string
		hashed    bool
	}{
		"by access token":                  {importID: "tok-sonarr", wantToken: "tok-sonarr", wantName: "Sonarr"},
		"by access token of a shared name": {importID: "tok-west", wantToken: "tok-west", wantName: "Grafana"},
		"by sha256 ID":                     {importID: westID, wantToken: "tok-west", wantName: "Grafana", hashed: true},
		"by unique app name":               {importID: "Sonarr", wantToken: "tok-sonarr", wantName: "Sonarr"},
		"by shared app name":               {importID: "Grafana", wantError: `2 API keys have the app name "Grafana". Import one of them by its sha256: ID or access token.`},
		"by app name in another case":      {importID: "sonarr", wantError: `No API key has "sonarr" as its access token, sha256: ID or app name.`},
		"by unknown ID":                    {importID: "missing", wantError: `No API key has "missing" as its access token, sha256: ID or app name.`},
		"by unknown sha256 ID":             {importID: "sha256:" + accessTokenSHA256("tok-gone"), wantError: fmt.Sprintf("No API key has %q as its access token, sha256: ID or app name.", "sha256:"+accessTokenSHA256("tok-gone"))},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			r := &APIKeyResource{}
			configure(t, r, apiKeyClient(t, keys))
			s := schemaOf(r)
			resp := resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}}
			r.ImportState(ctx, resource.ImportStateRequest{ID: tc.importID}, &resp)

			if tc.wantError != "" {
				if len(resp.Diagnostics.Errors()) != 1 || resp.Diagnostics.Errors()[0].Detail() != tc.wantError {
					t.Fatalf("ImportState() = %v, want one error %q", resp.Diagnostics, tc.wantError)
				}
				for _, k := range keys {
					if strings.Contains(resp.Diagnostics.Errors()[0].Detail(), k.AccessToken) {
						t.Errorf("error %q holds the access token %s", resp.Diagnostics.Errors()[0].Detail(), k.AccessToken)
					}
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("ImportState() = %v", resp.Diagnostics)
			}
			got := apiKeyModelOf(t, resp.State)
			want := APIKeyResourceModel{
				ID:                types.StringValue(tc.wantToken),
				AppName:           types.StringValue(tc.wantName),
				AccessToken:       types.StringValue(tc.wantToken),
				StoreAccessToken:  types.BoolValue(true),
				AccessTokenSHA256: types.StringValue(accessTokenSHA256(tc.wantToken)),
			}
			if tc.hashed {
				want = hashedAPIKeyState(tc.wantToken, tc.wantName)
			}
			if got != want {
				t.Errorf("imported %+v, want %+v", got, want)
			}
		})
	}
}
