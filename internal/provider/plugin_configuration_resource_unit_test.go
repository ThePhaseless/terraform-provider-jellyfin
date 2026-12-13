// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

// TestUnitPluginIDPlan runs each plugin configuration resource's plugin_id
// plan modifiers in order, handing each the previous one's plan value as the
// framework does.
func TestUnitPluginIDPlan(t *testing.T) {
	ctx := t.Context()
	const dashed = "94879a0c-da24-4eb1-aa06-f28b4b9333b1"

	cases := []struct {
		name    string
		state   types.String
		config  types.String
		plan    types.String
		replace bool
	}{
		{"dash-free spelling of the GUID in state", types.StringValue(dashed), types.StringValue("94879a0cda244eb1aa06f28b4b9333b1"), types.StringValue(dashed), false},
		{"dashed spelling of the GUID in state", types.StringValue("94879a0cda244eb1aa06f28b4b9333b1"), types.StringValue(dashed), types.StringValue("94879a0cda244eb1aa06f28b4b9333b1"), false},
		{"upper-case spelling of the GUID in state", types.StringValue(dashed), types.StringValue("94879A0C-DA24-4EB1-AA06-F28B4B9333B1"), types.StringValue(dashed), false},
		{"different GUID", types.StringValue(dashed), types.StringValue("505ce9d1d91642fa86ca673ef241d7df"), types.StringValue("505ce9d1d91642fa86ca673ef241d7df"), true},
		{"unknown until apply", types.StringValue(dashed), types.StringUnknown(), types.StringUnknown(), true},
		{"create", types.StringNull(), types.StringValue(dashed), types.StringValue(dashed), false},
	}

	for _, r := range []resource.Resource{NewPluginConfigurationResource(), &JellyfinSecurityPluginConfigurationResource{}} {
		typeName := resourceTypeName(ctx, r)
		resourceSchema := schemaOf(r)
		attr, ok := resourceSchema.Attributes["plugin_id"].(schema.StringAttribute)
		if !ok {
			t.Fatalf("%s: plugin_id is %T, want schema.StringAttribute", typeName, resourceSchema.Attributes["plugin_id"])
		}

		// RequiresReplace skips a create or a destroy, which it tells apart by
		// a null state or plan object.
		typ, ok := resourceSchema.Type().TerraformType(ctx).(tftypes.Object)
		if !ok {
			t.Fatalf("%s: schema type is not an object", typeName)
		}
		attrs := make(map[string]tftypes.Value, len(typ.AttributeTypes))
		for name, attrType := range typ.AttributeTypes {
			attrs[name] = tftypes.NewValue(attrType, nil)
		}
		object := tftypes.NewValue(typ, attrs)

		for _, c := range cases {
			t.Run(typeName+"/"+c.name, func(t *testing.T) {
				req := planmodifier.StringRequest{
					ConfigValue: c.config,
					StateValue:  c.state,
					PlanValue:   c.config,
					State:       tfsdk.State{Schema: resourceSchema, Raw: object},
					Plan:        tfsdk.Plan{Schema: resourceSchema, Raw: object},
				}
				if c.state.IsNull() {
					req.State.Raw = tftypes.NewValue(typ, nil)
				}
				replace := false
				for _, m := range attr.PlanModifiers {
					resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
					m.PlanModifyString(ctx, req, resp)
					if resp.Diagnostics.HasError() {
						t.Fatalf("plan modifier: %v", resp.Diagnostics.Errors())
					}
					req.PlanValue = resp.PlanValue
					replace = replace || resp.RequiresReplace
				}
				if !req.PlanValue.Equal(c.plan) || replace != c.replace {
					t.Errorf("plan = %v, replace %t; want %v, replace %t", req.PlanValue, replace, c.plan, c.replace)
				}
			})
		}
	}
}

// Jellyfin replaces a plugin's configuration with the one posted and serves
// every key back, those the configuration leaves out with their defaults; a
// configuration that names some keys reads back as itself.
func TestUnitPluginConfigurationReadsBackTheKeysItManages(t *testing.T) {
	ctx := t.Context()
	const defaults = `{"Server": "https://musicbrainz.org", "RateLimit": 1, "ReplaceArtistName": false}`
	stored := defaults
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, stored)
		case http.MethodPost:
			var posted map[string]any
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
			var merged map[string]any
			if err := json.Unmarshal([]byte(defaults), &merged); err != nil {
				t.Fatal(err)
			}
			maps.Copy(merged, posted)
			b, _ := json.Marshal(merged)
			stored = string(b)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	r := &PluginConfigurationResource{client: client.NewClient(srv.URL, "k")}
	s := schemaOf(r)
	null := tftypes.NewValue(s.Type().TerraformType(ctx), nil)
	configured := `{"Server": "https://mb.example"}`

	plan := tfsdk.Plan{Schema: s, Raw: null}
	if d := plan.Set(ctx, &PluginConfigurationResourceModel{ID: types.StringUnknown(), PluginID: types.StringValue("mb"), Configuration: jsontypes.NewNormalizedValue(configured)}); d.HasError() {
		t.Fatal(d)
	}
	created := resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: null}}
	r.Create(ctx, resource.CreateRequest{Config: tfsdk.Config{Schema: s, Raw: plan.Raw}, Plan: plan}, &created)
	if created.Diagnostics.HasError() {
		t.Fatal(created.Diagnostics)
	}
	read := resource.ReadResponse{State: created.State}
	r.Read(ctx, resource.ReadRequest{State: created.State}, &read)
	if read.Diagnostics.HasError() {
		t.Fatal(read.Diagnostics)
	}
	var got PluginConfigurationResourceModel
	if d := read.State.Get(ctx, &got); d.HasError() {
		t.Fatal(d)
	}
	if equal, d := got.Configuration.StringSemanticEquals(ctx, jsontypes.NewNormalizedValue(configured)); d.HasError() || !equal {
		t.Errorf("refreshed configuration_json = %s, want the configured %s", got.Configuration.ValueString(), configured)
	}

	// An import has no configuration to follow and reads every key.
	imported := tfsdk.State{Schema: s, Raw: null}
	if d := imported.SetAttribute(ctx, path.Root("plugin_id"), types.StringValue("mb")); d.HasError() {
		t.Fatal(d)
	}
	read = resource.ReadResponse{State: imported}
	r.Read(ctx, resource.ReadRequest{State: imported}, &read)
	if d := read.State.Get(ctx, &got); d.HasError() || !strings.Contains(got.Configuration.ValueString(), "RateLimit") {
		t.Errorf("imported configuration_json = %s (%v), want every served key", got.Configuration.ValueString(), d)
	}
	if !got.Merge.Equal(types.BoolValue(false)) {
		t.Errorf("imported merge = %v, want false", got.Merge)
	}
}

func TestUnitPostedConfiguration(t *testing.T) {
	wo := path.Root("configuration_json_wo")
	cfg := path.Root("configuration_json")
	cases := []struct {
		name, configuration, wo, served string
		merge                           bool
		want                            string
		errPath                         path.Path
		errHas                          string
	}{
		{name: "legacy path is byte-identical", configuration: "[1]", want: "[1]"},
		{name: "nested addition", configuration: `{"O":{"e":{"Id":"x"}}}`, wo: `{"O":{"e":{"Secret":"s3"}}}`, want: `{"O":{"e":{"Id":"x","Secret":"s3"}}}`},
		{name: "new top-level key", configuration: `{"A":1}`, wo: `{"Token":"s3"}`, want: `{"A":1,"Token":"s3"}`},
		{name: "wo sets a scalar key", configuration: `{"RateLimit":1}`, wo: `{"RateLimit":"s3cr3t"}`, errPath: wo, errHas: "RateLimit"},
		{name: "object against scalar", configuration: `{"O":{"a":1}}`, wo: `{"O":"s3cr3t"}`, errPath: wo, errHas: "O is set"},
		{name: "nested scalar collision", configuration: `{"O":{"a":1}}`, wo: `{"O":{"a":"s3cr3t"}}`, errPath: wo, errHas: "O.a is set"},
		{name: "wo key in another case", configuration: `{"RateLimit":1}`, wo: `{"ratelimit":"s3cr3t"}`, errPath: wo, errHas: "ratelimit is set"},
		{name: "wo object key in another case", configuration: `{"OidConfigs":{"a":{"Id":"x"}}}`, wo: `{"oidConfigs":{"a":{"S":"s3cr3t"}}}`, errPath: wo, errHas: "oidConfigs is set"},
		{name: "nested key in another case", configuration: `{"O":{"Id":"x"}}`, wo: `{"O":{"id":"s3cr3t"}}`, errPath: wo, errHas: "O.id is set"},
		{name: "lists at the same key", configuration: `{"L":[1]}`, wo: `{"L":["s3cr3t"]}`, errPath: wo, errHas: "L is set"},
		{name: "wo is a string", configuration: `{}`, wo: `"s3cr3t"`, errPath: wo},
		{name: "wo is a list", configuration: `{}`, wo: `["s3cr3t"]`, errPath: wo},
		{name: "wo is invalid JSON", configuration: `{}`, wo: `{"a":s3cr3t`, errPath: wo},
		{name: "wo has trailing data", configuration: `{}`, wo: `{"a":1}{"b":"s3cr3t"}`, errPath: wo},
		{name: "configuration not an object with wo", configuration: "[1]", wo: `{"a":1}`, errPath: cfg},
		{name: "merge keeps served keys", configuration: `{"B":{"X":5},"L":[3]}`, served: `{"A":1,"B":{"X":1,"Y":2},"L":[1,2],"Big":12345678901234567890}`, merge: true, want: `{"A":1,"B":{"X":5,"Y":2},"L":[3],"Big":12345678901234567890}`},
		{name: "merge with wo", configuration: `{"B":{"X":5}}`, wo: `{"B":{"S":"s3"}}`, served: `{"A":1,"B":{"X":1}}`, merge: true, want: `{"A":1,"B":{"X":5,"S":"s3"}}`},
		{name: "merge with configuration not an object", configuration: "[1]", served: `{}`, merge: true, errPath: cfg},
		{name: "merge with served not an object", configuration: `{}`, served: `[1]`, merge: true, errPath: cfg},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := types.StringNull()
			if c.wo != "" {
				w = types.StringValue(c.wo)
			}
			got, p, err := postedConfiguration(c.configuration, w, c.served, c.merge)
			if len(c.errPath.Steps()) == 0 {
				if err != nil {
					t.Fatal(err)
				}
				if c.name == "legacy path is byte-identical" {
					if got != c.want {
						t.Errorf("got %s, want %s", got, c.want)
					}
					return
				}
				g, _ := normalizeJSON(got)
				w, _ := normalizeJSON(c.want)
				if g != w {
					t.Errorf("got %s, want %s", got, c.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("got %s, want an error", got)
			}
			if !p.Equal(c.errPath) {
				t.Errorf("error path %s, want %s", p, c.errPath)
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("error leaks the write-only value: %v", err)
			}
			if !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("error %q does not contain %q", err, c.errHas)
			}
		})
	}
}

// pluginConfigurationRaw returns the raw object of a model, for a Config,
// Plan or State.
func pluginConfigurationRaw(t *testing.T, s schema.Schema, m PluginConfigurationResourceModel) tftypes.Value {
	t.Helper()
	st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}
	if d := st.Set(t.Context(), &m); d.HasError() {
		t.Fatal(d)
	}
	return st.Raw
}

func TestUnitPluginConfigurationValidateConfig(t *testing.T) {
	r := &PluginConfigurationResource{}
	s := schemaOf(r)
	model := func(configuration jsontypes.Normalized, wo types.String, merge bool) PluginConfigurationResourceModel {
		return PluginConfigurationResourceModel{
			ID: types.StringNull(), PluginID: types.StringValue("p"), Configuration: configuration,
			Merge: types.BoolValue(merge), ConfigurationWO: wo, ConfigurationWOVersion: types.Int64Value(1),
		}
	}
	cases := []struct {
		name    string
		m       PluginConfigurationResourceModel
		errPath path.Path
	}{
		{"collision", model(jsontypes.NewNormalizedValue(`{"A":1}`), types.StringValue(`{"A":2}`), false), path.Root("configuration_json_wo")},
		{"write-only value empty", model(jsontypes.NewNormalizedValue(`{"A":1}`), types.StringValue(""), false), path.Root("configuration_json_wo")},
		{"write-only value unknown", model(jsontypes.NewNormalizedValue(`{"A":1}`), types.StringUnknown(), false), path.Path{}},
		{"configuration unknown", model(jsontypes.NewNormalizedUnknown(), types.StringValue(`{"A":2}`), false), path.Path{}},
		{"nested addition", model(jsontypes.NewNormalizedValue(`{"O":{"a":1}}`), types.StringValue(`{"O":{"b":2}}`), false), path.Path{}},
		{"merge with a list", model(jsontypes.NewNormalizedValue(`[1]`), types.StringNull(), true), path.Root("configuration_json")},
		{"write-only value with a list", model(jsontypes.NewNormalizedValue(`[1]`), types.StringValue(`{"a":1}`), false), path.Root("configuration_json")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: pluginConfigurationRaw(t, s, c.m)}}, &resp)
			errs := resp.Diagnostics.Errors()
			if len(c.errPath.Steps()) == 0 {
				if len(errs) != 0 {
					t.Fatalf("unexpected errors: %v", errs)
				}
				return
			}
			if len(errs) != 1 || errs[0].Summary() != "Invalid plugin configuration" {
				t.Fatalf("errors = %v, want one Invalid plugin configuration", errs)
			}
			withPath, ok := errs[0].(diag.DiagnosticWithPath)
			if !ok || !withPath.Path().Equal(c.errPath) {
				t.Errorf("error %v, want it at %s", errs[0], c.errPath)
			}
		})
	}
}

func TestUnitPluginConfigurationWriteOnlySchema(t *testing.T) {
	s := schemaOf(NewPluginConfigurationResource())
	wo, ok := s.Attributes["configuration_json_wo"].(schema.StringAttribute)
	if !ok || !wo.WriteOnly || !wo.Sensitive || !wo.Optional || wo.Computed {
		t.Errorf("configuration_json_wo = %#v, want an optional, sensitive, write-only string", s.Attributes["configuration_json_wo"])
	}
	version, ok := s.Attributes["configuration_json_wo_version"].(schema.Int64Attribute)
	if !ok || !version.Optional || version.WriteOnly {
		t.Errorf("configuration_json_wo_version = %#v, want an optional int64", s.Attributes["configuration_json_wo_version"])
	}
	merge, ok := s.Attributes["merge"].(schema.BoolAttribute)
	if !ok || !merge.Optional || !merge.Computed || merge.Default == nil {
		t.Fatalf("merge = %#v, want an optional, computed bool with a default", s.Attributes["merge"])
	}
	var resp defaults.BoolResponse
	merge.Default.DefaultBool(t.Context(), defaults.BoolRequest{}, &resp)
	if !resp.PlanValue.Equal(types.BoolValue(false)) {
		t.Errorf("merge default = %v, want false", resp.PlanValue)
	}
}

// With merge, keys set outside Terraform survive a write, and the write-only
// value is posted but never stored in state; without merge the posted body is
// the configuration and the write-only value alone.
func TestUnitPluginConfigurationMergeKeepsOutsideKeys(t *testing.T) {
	ctx := t.Context()
	stored := `{"Server":"https://musicbrainz.org","RateLimit":1,"Outside":{"Keep":true}}`
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, stored)
		case http.MethodPost:
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			posted, stored = string(b), string(b)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	r := &PluginConfigurationResource{client: client.NewClient(srv.URL, "k")}
	s := schemaOf(r)
	model := func(merge bool, wo types.String) PluginConfigurationResourceModel {
		return PluginConfigurationResourceModel{
			ID: types.StringUnknown(), PluginID: types.StringValue("mb"), Configuration: jsontypes.NewNormalizedValue(`{"RateLimit":2}`),
			Merge: types.BoolValue(merge), ConfigurationWO: wo, ConfigurationWOVersion: types.Int64Value(1),
		}
	}
	const secret = `{"Token":"s3cr3t"}`
	equalJSON := func(got, want string) bool {
		g, err := normalizeJSON(got)
		if err != nil {
			t.Fatal(err)
		}
		w, _ := normalizeJSON(want)
		return g == w
	}

	created := resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{
		Config: tfsdk.Config{Schema: s, Raw: pluginConfigurationRaw(t, s, model(true, types.StringValue(secret)))},
		Plan:   tfsdk.Plan{Schema: s, Raw: pluginConfigurationRaw(t, s, model(true, types.StringNull()))},
	}, &created)
	if created.Diagnostics.HasError() {
		t.Fatal(created.Diagnostics)
	}
	if want := `{"Server":"https://musicbrainz.org","RateLimit":2,"Outside":{"Keep":true},"Token":"s3cr3t"}`; !equalJSON(posted, want) {
		t.Errorf("posted %s, want %s", posted, want)
	}
	var got PluginConfigurationResourceModel
	if d := created.State.Get(ctx, &got); d.HasError() {
		t.Fatal(d)
	}
	if !equalJSON(got.Configuration.ValueString(), `{"RateLimit":2}`) || !got.Merge.ValueBool() {
		t.Errorf("state configuration_json = %s, merge = %v; want {\"RateLimit\":2} and true", got.Configuration.ValueString(), got.Merge)
	}
	if strings.Contains(fmt.Sprint(created.State.Raw), "s3cr3t") {
		t.Errorf("state holds the write-only value: %v", created.State.Raw)
	}

	updated := resource.UpdateResponse{State: created.State}
	r.Update(ctx, resource.UpdateRequest{
		Config: tfsdk.Config{Schema: s, Raw: pluginConfigurationRaw(t, s, model(false, types.StringValue(secret)))},
		Plan:   tfsdk.Plan{Schema: s, Raw: pluginConfigurationRaw(t, s, model(false, types.StringNull()))},
		State:  created.State,
	}, &updated)
	if updated.Diagnostics.HasError() {
		t.Fatal(updated.Diagnostics)
	}
	if want := `{"RateLimit":2,"Token":"s3cr3t"}`; !equalJSON(posted, want) {
		t.Errorf("posted %s, want %s", posted, want)
	}
	if strings.Contains(fmt.Sprint(updated.State.Raw), "s3cr3t") {
		t.Errorf("state holds the write-only value: %v", updated.State.Raw)
	}
}
