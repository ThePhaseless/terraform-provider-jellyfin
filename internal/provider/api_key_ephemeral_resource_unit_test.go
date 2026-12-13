// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// apiKeyEphemeralConfig is the config object of the ephemeral jellyfin_api_key
// with hash and name set, each null when empty.
func apiKeyEphemeralConfig(t *testing.T, e ephemeral.EphemeralResource, hash, name string) (tftypes.Type, tftypes.Value) {
	t.Helper()
	var s ephemeral.SchemaResponse
	e.Schema(t.Context(), ephemeral.SchemaRequest{}, &s)
	typ := s.Schema.Type().TerraformType(t.Context())
	orNull := func(v string) tftypes.Value {
		if v == "" {
			return tftypes.NewValue(tftypes.String, nil)
		}
		return tftypes.NewValue(tftypes.String, v)
	}
	return typ, tftypes.NewValue(typ, map[string]tftypes.Value{
		"access_token_sha256": orNull(hash),
		"app_name":            orNull(name),
		"access_token":        orNull(""),
	})
}

func TestUnitAPIKeyEphemeralOpen(t *testing.T) {
	cases := map[string]struct {
		hash, name          string
		wantToken, wantName string
		wantError           string
	}{
		"by hash of a shared name": {hash: accessTokenSHA256("tok-west"), wantToken: "tok-west", wantName: "Grafana"},
		"by unique app name":       {name: "Sonarr", wantToken: "tok-sonarr", wantName: "Sonarr"},
		"by shared app name":       {name: "Grafana", wantError: `2 API keys have the app name "Grafana". Read one of them by its access_token_sha256.`},
		"by unknown hash":          {hash: accessTokenSHA256("tok-gone"), wantError: fmt.Sprintf("No API key has the access token SHA-256 %q.", accessTokenSHA256("tok-gone"))},
		"by unknown app name":      {name: "Radarr", wantError: `No API key has the app name "Radarr".`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := &APIKeyEphemeralResource{}
			e.Configure(t.Context(),
				ephemeral.ConfigureRequest{ProviderData: apiKeyClient(t, apiKeyUnitKeys)}, &ephemeral.ConfigureResponse{})

			var s ephemeral.SchemaResponse
			e.Schema(t.Context(), ephemeral.SchemaRequest{}, &s)
			typ, config := apiKeyEphemeralConfig(t, e, tc.hash, tc.name)
			resp := ephemeral.OpenResponse{Result: tfsdk.EphemeralResultData{Schema: s.Schema, Raw: tftypes.NewValue(typ, nil)}}
			e.Open(t.Context(), ephemeral.OpenRequest{Config: tfsdk.Config{Schema: s.Schema, Raw: config}}, &resp)

			if tc.wantError != "" {
				if len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Detail() != tc.wantError {
					t.Fatalf("diagnostics = %v, want one error %q", resp.Diagnostics, tc.wantError)
				}
				for _, k := range apiKeyUnitKeys {
					if strings.Contains(resp.Diagnostics[0].Detail(), k.AccessToken) {
						t.Errorf("error detail reveals the token %q", k.AccessToken)
					}
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			var got APIKeyEphemeralResourceModel
			if d := resp.Result.Get(t.Context(), &got); d.HasError() {
				t.Fatal(d)
			}
			if got.AccessToken.ValueString() != tc.wantToken || got.AppName.ValueString() != tc.wantName ||
				got.AccessTokenSHA256.ValueString() != accessTokenSHA256(tc.wantToken) {
				t.Errorf("result = %+v, want token %q, app name %q and its hash", got, tc.wantToken, tc.wantName)
			}
		})
	}
}

// TestUnitAPIKeyEphemeralNeedsExactlyOneSelector validates configs through the
// provider server, as Terraform does before Open.
func TestUnitAPIKeyEphemeralNeedsExactlyOneSelector(t *testing.T) {
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		hash, name string
		wantError  bool
	}{
		"neither":  {wantError: true},
		"both":     {hash: accessTokenSHA256("tok-west"), name: "Grafana", wantError: true},
		"hash":     {hash: accessTokenSHA256("tok-west")},
		"app name": {name: "Grafana"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			typ, config := apiKeyEphemeralConfig(t, NewAPIKeyEphemeralResource(), tc.hash, tc.name)
			dv, err := tfprotov6.NewDynamicValue(typ, config)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := srv.ValidateEphemeralResourceConfig(t.Context(), &tfprotov6.ValidateEphemeralResourceConfigRequest{
				TypeName: "jellyfin_api_key",
				Config:   &dv,
			})
			if err != nil {
				t.Fatal(err)
			}
			var errs []string
			combination := false
			for _, d := range resp.Diagnostics {
				if d.Severity == tfprotov6.DiagnosticSeverityError {
					errs = append(errs, d.Summary+": "+d.Detail)
					combination = combination || d.Summary == "Invalid Attribute Combination"
				}
			}
			if tc.wantError && (!combination || len(errs) != 1) || !tc.wantError && len(errs) > 0 {
				t.Errorf("errors = %v, want the ExactlyOneOf error: %v", errs, tc.wantError)
			}
		})
	}
}
