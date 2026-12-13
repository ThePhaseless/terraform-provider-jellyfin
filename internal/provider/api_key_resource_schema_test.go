// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

func TestAPIKeyResourceIDIsSensitive(t *testing.T) {
	t.Parallel()

	s := schemaOf(&APIKeyResource{})
	attr, ok := s.Attributes["id"].(rschema.StringAttribute)
	if !ok {
		t.Fatalf("id attribute type = %T, want schema.StringAttribute", s.Attributes["id"])
	}
	if !attr.Sensitive {
		t.Fatal("id attribute must be sensitive because it mirrors access_token")
	}
}

// Another Create running at the same time adds a key of its own between the
// two listings; each resource must take the key it asked for.
func TestUnitCreatedAPIKeyTakesTheKeyOfItsApp(t *testing.T) {
	before := []client.APIKey{{AccessToken: "old", AppName: "grafana"}}
	after := []client.APIKey{
		{AccessToken: "old", AppName: "grafana"},
		{AccessToken: "tok-sonarr", AppName: "sonarr"},
		{AccessToken: "tok-radarr", AppName: "radarr"},
	}
	for _, test := range []struct {
		app, want string
		after     []client.APIKey
	}{
		{"radarr", "tok-radarr", after},
		{"sonarr", "tok-sonarr", after},
		{"renamed-by-the-server", "tok-sonarr", after[:2]},
		{"renamed-by-the-server", "", after},
		{"radarr", "", before},
	} {
		got := createdAPIKey(before, test.after, test.app)
		switch {
		case got == nil && test.want != "":
			t.Errorf("%s: found no key, want %s", test.app, test.want)
		case got != nil && got.AccessToken != test.want:
			t.Errorf("%s: took %s, want %q", test.app, got.AccessToken, test.want)
		}
	}
}

// A config without app_name plans the name Terraform; one that sets it keeps
// what it sets, since the attribute stays settable.
func TestAPIKeyResourceAppNameDefaultsToTerraform(t *testing.T) {
	t.Parallel()

	s := schemaOf(&APIKeyResource{})
	attr, ok := s.Attributes["app_name"].(rschema.StringAttribute)
	if !ok {
		t.Fatalf("app_name attribute type = %T, want schema.StringAttribute", s.Attributes["app_name"])
	}
	if !attr.Optional || !attr.Computed || attr.Required {
		t.Errorf("app_name optional %t, computed %t, required %t; want optional and computed", attr.Optional, attr.Computed, attr.Required)
	}

	var resp defaults.StringResponse
	attr.Default.DefaultString(t.Context(), defaults.StringRequest{}, &resp)
	if resp.PlanValue.ValueString() != "Terraform" {
		t.Errorf("default app_name = %v, want Terraform", resp.PlanValue)
	}
}

func TestAPIKeyResourceStoreAccessTokenDefaultsToTrue(t *testing.T) {
	t.Parallel()

	s := schemaOf(&APIKeyResource{})
	attr, ok := s.Attributes["store_access_token"].(rschema.BoolAttribute)
	if !ok {
		t.Fatalf("store_access_token attribute type = %T, want schema.BoolAttribute", s.Attributes["store_access_token"])
	}
	if !attr.Optional || !attr.Computed {
		t.Errorf("store_access_token optional %t, computed %t; want both", attr.Optional, attr.Computed)
	}

	var resp defaults.BoolResponse
	attr.Default.DefaultBool(t.Context(), defaults.BoolRequest{}, &resp)
	if !resp.PlanValue.ValueBool() {
		t.Errorf("default store_access_token = %v, want true", resp.PlanValue)
	}
}

// The hash reveals nothing of the token, so users can put it in for_each and outputs.
func TestAPIKeyResourceAccessTokenSHA256IsNotSensitive(t *testing.T) {
	t.Parallel()

	s := schemaOf(&APIKeyResource{})
	attr, ok := s.Attributes["access_token_sha256"].(rschema.StringAttribute)
	if !ok {
		t.Fatalf("access_token_sha256 attribute type = %T, want schema.StringAttribute", s.Attributes["access_token_sha256"])
	}
	if !attr.Computed || attr.Sensitive {
		t.Errorf("access_token_sha256 computed %t, sensitive %t; want computed and not sensitive", attr.Computed, attr.Sensitive)
	}
}

// UseStateForUnknown on these would plan the old value when store_access_token
// flips, and the new one Update returns would fail as an inconsistent result.
func TestAPIKeyResourceTokenAndIDKeepNoStateOnPlan(t *testing.T) {
	t.Parallel()

	s := schemaOf(&APIKeyResource{})
	for _, name := range []string{"access_token", "id"} {
		attr, ok := s.Attributes[name].(rschema.StringAttribute)
		if !ok {
			t.Fatalf("%s attribute type = %T, want schema.StringAttribute", name, s.Attributes[name])
		}
		if len(attr.PlanModifiers) != 0 {
			t.Errorf("%s has plan modifiers %v, want none", name, attr.PlanModifiers)
		}
	}
}
