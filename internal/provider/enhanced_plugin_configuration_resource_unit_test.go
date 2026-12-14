// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

// enhancedFixture returns a configuration document holding every setting the
// resource has an attribute for: its generated default where it has one, and
// a sample otherwise, with one element in each list.
func enhancedFixture(t *testing.T) map[string]any {
	t.Helper()
	attrs, _, _ := enhancedSchema()
	children := map[string][]enhancedProperty{}
	for _, p := range enhancedProperties {
		parent, _ := enhancedSplit(p.Path)
		children[parent] = append(children[parent], p)
	}
	var sample func(p enhancedProperty) any
	object := func(parent string) map[string]any {
		out := map[string]any{}
		for _, c := range children[parent] {
			_, key := enhancedSplit(c.Path)
			out[key] = sample(c)
		}
		return out
	}
	sample = func(p enhancedProperty) any {
		switch p.Type {
		case enhancedStringList:
			return []any{"x"}
		case enhancedIntList:
			return []any{1}
		case enhancedObject:
			return object(p.Path)
		case enhancedObjectList:
			return []any{object(p.Path)}
		}
		if p.Default != "" && p.Default != "null" {
			return json.RawMessage(p.Default)
		}
		switch p.Type {
		case enhancedBool:
			return true
		case enhancedString:
			if len(p.Enum) > 0 {
				return p.Enum[0]
			}
			return "x"
		default:
			return 1
		}
	}
	doc := map[string]any{}
	for _, p := range children[""] {
		if _, ok := attrs[enhancedName(p.Path, enhancedOverrides[p.Path])]; ok {
			doc[p.Path] = sample(p)
		}
	}
	return doc
}

func enhancedFixtureJSON(t *testing.T, doc map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestUnitEnhancedPluginRoundTrip(t *testing.T) {
	doc := enhancedFixture(t)
	if len(doc) < 400 {
		t.Fatalf("the fixture holds %d settings, want the generated table's", len(doc))
	}
	for _, key := range []string{"TMDB_API_KEY", "AnalyticsInstallSecret", "CustomTagRuleKey", "SonarrInstances"} {
		if _, ok := doc[key]; ok {
			t.Errorf("the fixture holds %s, which the resource does not read", key)
		}
	}
	checkRoundTrip[types.Object](t, mustWire(t, enhancedPluginWire), enhancedFixtureJSON(t, doc))
}

// A root object is written over the served one, so the fields the plan leaves
// unknown keep their served values.
func TestUnitEnhancedPluginDocumentMerge(t *testing.T) {
	ctx := t.Context()
	b := mustWire(t, enhancedPluginWire)
	doc := enhancedFixture(t)
	obj := readWire[types.Object](t, b, enhancedFixtureJSON(t, doc))

	caps, ok := obj.Attributes()["tag_group_caps"].(types.Object)
	if !ok {
		t.Fatalf("tag_group_caps is a %T", obj.Attributes()["tag_group_caps"])
	}
	capAttrs := map[string]attr.Value{}
	for name, typ := range caps.AttributeTypes(ctx) {
		if typ != types.Int64Type {
			t.Fatalf("tag_group_caps.%s is a %s, want a number", name, typ)
		}
		capAttrs[name] = types.Int64Unknown()
	}
	capAttrs["age_rating"] = types.Int64Value(3)
	attrs := obj.Attributes()
	attrs["tag_group_caps"] = types.ObjectValueMust(caps.AttributeTypes(ctx), capAttrs)
	plan := types.ObjectValueMust(b.AttrTypes, attrs)

	served := map[string]any{"AgeRating": 10, "Awards": 11, "Genre": 12, "NotInTheSchema": "kept"}
	doc["TagGroupCaps"] = served
	written := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(enhancedFixtureJSON(t, doc)), &written); err != nil {
		t.Fatal(err)
	}
	if d := b.OverlayModel(ctx, written, &plan); d.HasError() {
		t.Fatal(d)
	}
	served["AgeRating"] = 3
	checkSameJSON(t, written["TagGroupCaps"], enhancedFixtureJSON(t, served))
}

// enhancedPlan returns a plan of the resource read from fixture, for the
// Jellyfin Enhanced plugin, with the values sets holds.
func enhancedPlan(t *testing.T, fixture string, sets ...attrAt) tfsdk.Plan {
	t.Helper()
	ctx := t.Context()
	s := schemaOf(&EnhancedPluginConfigurationResource{})
	obj := readWire[types.Object](t, mustWire(t, enhancedPluginWire), fixture)
	plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	if d := plan.Set(ctx, obj); d.HasError() {
		t.Fatal(d)
	}
	sets = append([]attrAt{{path.Root("plugin_id"), types.StringValue(enhancedPluginID)}}, sets...)
	for _, a := range sets {
		if d := plan.SetAttribute(ctx, a.p, a.v); d.HasError() {
			t.Fatal(d)
		}
	}
	return plan
}

// summaries splits diags into the summaries of its errors and its warnings.
func summaries(diags diag.Diagnostics) (errs, warnings []string) {
	for _, d := range diags {
		if d.Severity() == diag.SeverityError {
			errs = append(errs, d.Summary())
		} else {
			warnings = append(warnings, d.Summary())
		}
	}
	return errs, warnings
}

func TestUnitEnhancedPluginApply(t *testing.T) {
	ctx := t.Context()
	const servedSecret, newSecret = "served-secret", "new-secret"
	doc := enhancedFixture(t)
	fixture := enhancedFixtureJSON(t, doc)
	doc["TMDB_API_KEY"] = servedSecret
	served := enhancedFixtureJSON(t, doc)
	cfg := "/Plugins/" + enhancedPluginID + "/Configuration"
	written := []string{"GET /Plugins", "GET " + cfg, "POST " + cfg, "GET " + cfg}
	other := client.InstalledPlugin{ID: jellyfinSecurityPluginID, Name: "JellyfinSecurity", Version: supportedSecurityPluginVersion(), Status: pluginStatusActive}

	for _, test := range []struct {
		name         string
		create       bool
		cfgVersion   int64
		status       string
		plugins      []client.InstalledPlugin
		wantSent     string
		wantRequests []string
		wantErrors   []string
	}{
		{name: "create", create: true, cfgVersion: 1, wantSent: newSecret, wantRequests: written},
		{name: "update, version unchanged", cfgVersion: 1, wantSent: servedSecret, wantRequests: written},
		{name: "update, version bumped", cfgVersion: 2, wantSent: newSecret, wantRequests: written},
		{name: "disabled", create: true, cfgVersion: 1, status: pluginStatusDisabled, wantRequests: written[:1], wantErrors: []string{"Jellyfin Enhanced plugin not loaded"}},
		{name: "only another plugin installed", create: true, cfgVersion: 1, plugins: []client.InstalledPlugin{other}, wantRequests: written[:1], wantErrors: []string{"Jellyfin Enhanced plugin not installed"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := &securityPluginServer{pluginID: enhancedPluginID, version: supportedEnhancedPluginVersion(), status: test.status, plugins: test.plugins, config: served}
			r := &EnhancedPluginConfigurationResource{client: srv.client(t)}
			prior := tfsdk.State(enhancedPlan(t, fixture, woVersion("tmdb_api_key", 1)))
			plan := enhancedPlan(t, fixture, woVersion("tmdb_api_key", test.cfgVersion))
			config := tfsdk.Config(enhancedPlan(t, fixture, woVersion("tmdb_api_key", test.cfgVersion),
				attrAt{path.Root("tmdb_api_key_wo"), types.StringValue(newSecret)}))

			var diags diag.Diagnostics
			var state tfsdk.State
			if test.create {
				resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)}}
				r.Create(ctx, resource.CreateRequest{Config: config, Plan: plan}, &resp)
				diags, state = resp.Diagnostics, resp.State
			} else {
				resp := resource.UpdateResponse{State: prior}
				r.Update(ctx, resource.UpdateRequest{Config: config, Plan: plan, State: prior}, &resp)
				diags, state = resp.Diagnostics, resp.State
			}

			if errs, warnings := summaries(diags); !slices.Equal(errs, test.wantErrors) || len(warnings) > 0 {
				t.Errorf("errors %q and warnings %q, want %q and none", errs, warnings, test.wantErrors)
			}
			if !slices.Equal(srv.requests, test.wantRequests) {
				t.Errorf("requests %q, want %q", srv.requests, test.wantRequests)
			}
			if test.wantErrors != nil {
				return
			}
			var posted struct {
				TMDBAPIKey string `json:"TMDB_API_KEY"`
			}
			if err := json.Unmarshal([]byte(srv.posted), &posted); err != nil || posted.TMDBAPIKey != test.wantSent {
				t.Errorf("posted TMDB_API_KEY %q (%v), want %q", posted.TMDBAPIKey, err, test.wantSent)
			}
			var id types.String
			if d := state.GetAttribute(ctx, path.Root("id"), &id); d.HasError() || id.ValueString() != enhancedPluginID {
				t.Errorf("state id %s, want %s (%v)", id, enhancedPluginID, d)
			}
			if raw := state.Raw.String(); strings.Contains(raw, servedSecret) || strings.Contains(raw, newSecret) {
				t.Error("the state holds the secret")
			}
		})
	}
}

// Read imports the configuration and only warns about the plugin: a plugin
// Jellyfin cannot list now still has a configuration to read.
func TestUnitEnhancedPluginReadIsQuiet(t *testing.T) {
	ctx := t.Context()
	const servedSecret = "served-secret"
	doc := enhancedFixture(t)
	doc["TMDB_API_KEY"] = servedSecret
	doc["ToastDuration"] = 4321
	served := enhancedFixtureJSON(t, doc)
	listed := func(version, status string) []client.InstalledPlugin {
		return []client.InstalledPlugin{{ID: enhancedPluginID, Name: "Jellyfin Enhanced", Version: version, Status: status}}
	}

	for _, test := range []struct {
		name         string
		pluginsFail  bool
		plugins      []client.InstalledPlugin
		wantWarnings []string
	}{
		{name: "plugins cannot be listed", pluginsFail: true},
		{name: "listed only as pending deletion", plugins: listed(supportedEnhancedPluginVersion(), pluginStatusDeleted)},
		{name: "at the supported version", plugins: listed(supportedEnhancedPluginVersion(), pluginStatusActive)},
		{
			name:         "newer than supported",
			plugins:      listed("999.0.0.0", pluginStatusActive),
			wantWarnings: []string{"Jellyfin Enhanced plugin version newer than supported"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := &securityPluginServer{pluginID: enhancedPluginID, pluginsFail: test.pluginsFail, plugins: test.plugins, config: served}
			r := &EnhancedPluginConfigurationResource{client: srv.client(t)}
			s := schemaOf(r)
			imported := resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}}
			r.ImportState(ctx, resource.ImportStateRequest{ID: enhancedPluginID}, &imported)
			if imported.Diagnostics.HasError() {
				t.Fatal(imported.Diagnostics)
			}
			resp := resource.ReadResponse{State: imported.State}
			r.Read(ctx, resource.ReadRequest{State: imported.State}, &resp)

			if errs, warnings := summaries(resp.Diagnostics); len(errs) > 0 || !slices.Equal(warnings, test.wantWarnings) {
				t.Errorf("errors %q and warnings %q, want none and %q", errs, warnings, test.wantWarnings)
			}
			var toast types.Int64
			var id types.String
			resp.Diagnostics.Append(resp.State.GetAttribute(ctx, path.Root("toast_duration"), &toast)...)
			resp.Diagnostics.Append(resp.State.GetAttribute(ctx, path.Root("id"), &id)...)
			if toast.ValueInt64() != 4321 || id.ValueString() != enhancedPluginID {
				t.Errorf("state toast_duration %s and id %s, want 4321 and %s (%v)", toast, id, enhancedPluginID, resp.Diagnostics)
			}
			// The state prints its values, the served toast duration among them.
			if raw := resp.State.Raw.String(); strings.Contains(raw, servedSecret) || !strings.Contains(raw, "4321") {
				t.Errorf("the state holds the served secret, or prints no values: %s", raw)
			}
		})
	}
}

func TestUnitEnhancedPluginIDValidator(t *testing.T) {
	ctx := t.Context()
	a, ok := schemaOf(&EnhancedPluginConfigurationResource{}).Attributes["plugin_id"].(rschema.StringAttribute)
	if !ok {
		t.Fatal("plugin_id is not a string attribute")
	}
	for id, valid := range map[string]bool{
		enhancedPluginID:                   true,
		"F69E946A4B3C4E9A8F0A8D7C1B2C4D9B": true,
		jellyfinSecurityPluginID:           false,
		enhancedPluginID + "0":             false,
	} {
		var resp validator.StringResponse
		for _, v := range a.Validators {
			v.ValidateString(ctx, validator.StringRequest{Path: path.Root("plugin_id"), ConfigValue: types.StringValue(id)}, &resp)
		}
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("plugin_id %q: errors %v, want valid=%t", id, resp.Diagnostics, valid)
		}
	}
}
