// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/wire"
)

func TestUnitEnhancedAttributeNames(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]string{
		"TMDB_API_KEY":                 "tmdb_api_key",
		"LongPress2xEnabled":           "long_press_2x_enabled",
		"JellyseerrEnable4KRequests":   "jellyseerr_enable_4k_requests",
		"AutoMovieRequestFallbackOn4k": "auto_movie_request_fallback_on_4k",
		"ShowHDRTag":                   "show_hdr_tag",
		"ItemId":                       "item_id",
		"Route2Xbox":                   "route_2_xbox",
	} {
		if got := enhancedAttrName(key); got != want {
			t.Errorf("enhancedAttrName(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestUnitEnhancedOverridesMatchTheTable(t *testing.T) {
	t.Parallel()
	props := map[string]enhancedProperty{}
	for _, p := range enhancedProperties {
		props[p.Path] = p
	}
	for path, o := range enhancedOverrides {
		p, ok := props[path]
		if !ok {
			t.Errorf("override %s names no generated setting", path)
			continue
		}
		if strings.Contains(path, ".") && (o.Exclude != "" || o.Secret != enhancedSecretFromTable) {
			t.Errorf("override %s: Exclude and Secret apply to root settings only", path)
		}
		if o.Secret == enhancedSecretYes && p.Type != enhancedString {
			t.Errorf("override %s: only a string setting can be made write-only", path)
		}
		if !enhancedOverrideFits(p.Type, o) {
			t.Errorf("override %s: its validators do not fit the setting's type", path)
		}
	}
	for _, p := range enhancedProperties {
		if strings.Contains(p.Path, ".") {
			continue
		}
		o := enhancedOverrides[p.Path]
		// A non-string setting that looks like a credential would vanish
		// from the schema; a person decides whether it is one.
		if p.Secret && p.Type != enhancedString && o.Exclude == "" && o.Secret != enhancedSecretNo {
			t.Errorf("%s looks like a credential but is not a string: exclude it or set Secret: enhancedSecretNo", p.Path)
		}
		if strings.HasSuffix(p.Path, "CustomTabJeOwned") && o.Exclude == "" {
			t.Errorf("%s records tab ownership the plugin manages: exclude it", p.Path)
		}
	}
}

func TestUnitEnhancedSchemaExcludeWinsOverSecret(t *testing.T) {
	t.Parallel()
	attrs, _, secrets := enhancedSchema()
	excluded := 0
	for path, o := range enhancedOverrides {
		if o.Exclude == "" {
			continue
		}
		excluded++
		name := enhancedName(path, o)
		for _, n := range []string{name, name + woSuffix, name + woVersionSuffix} {
			if _, ok := attrs[n]; ok {
				t.Errorf("excluded %s has attribute %s", path, n)
			}
		}
		if slices.ContainsFunc(secrets, func(s enhancedSecret) bool { return s.Key == path }) {
			t.Errorf("excluded %s is in the secret list", path)
		}
	}
	for _, path := range []string{"AnalyticsInstallSecret", "CustomTagRuleKey"} {
		if enhancedOverrides[path].Exclude == "" {
			t.Errorf("%s must be excluded", path)
		}
	}
	if excluded != 18 {
		t.Errorf("%d excluded settings, want 18", excluded)
	}

	_, _, secrets = buildEnhancedSchema(
		[]enhancedProperty{{Path: "HiddenToken", Type: enhancedString, Secret: true}},
		map[string]enhancedOverride{"HiddenToken": {Exclude: "test", Secret: enhancedSecretYes}},
	)
	if len(secrets) != 0 {
		t.Errorf("excluded secret yields secrets %v", secrets)
	}
}

func TestUnitEnhancedSchemaSecretsAreWriteOnly(t *testing.T) {
	t.Parallel()
	attrs, _, secrets := enhancedSchema()
	var want []enhancedSecret
	for _, p := range enhancedProperties {
		o := enhancedOverrides[p.Path]
		secret := o.Secret == enhancedSecretYes || p.Secret && o.Secret != enhancedSecretNo
		if strings.Contains(p.Path, ".") || !secret || o.Exclude != "" {
			continue
		}
		name := enhancedName(p.Path, o)
		want = append(want, enhancedSecret{Key: p.Path, Name: name})
		if _, ok := attrs[name]; ok {
			t.Errorf("secret %s has the readable attribute %s", p.Path, name)
		}
		wo, ok := attrs[name+woSuffix].(schema.StringAttribute)
		if !ok || !wo.WriteOnly || !wo.Sensitive || wo.Computed {
			t.Errorf("%s%s = %#v, want a write-only sensitive string", name, woSuffix, attrs[name+woSuffix])
		}
		if _, ok := attrs[name+woVersionSuffix].(schema.Int64Attribute); !ok {
			t.Errorf("%s%s = %T, want an int64 attribute", name, woVersionSuffix, attrs[name+woVersionSuffix])
		}
	}
	if !slices.Equal(secrets, want) {
		t.Errorf("secrets = %v, want %v", secrets, want)
	}
	for _, s := range []enhancedSecret{{"TMDB_API_KEY", "tmdb_api_key"}, {"SonarrInstances", "sonarr_instances"}, {"RadarrInstances", "radarr_instances"}} {
		if !slices.Contains(secrets, s) {
			t.Errorf("secrets lack %v", s)
		}
	}
}

func TestUnitEnhancedSchemaLeavesOutWhatItCannotMap(t *testing.T) {
	t.Parallel()
	attrs, opts, secrets := buildEnhancedSchema([]enhancedProperty{
		{Path: "ApiKeys", Type: enhancedStringList, Secret: true},
		{Path: "Odd", Type: enhancedUnsupported, Note: "Dictionary<string, int>"},
		{Path: "Plain", Type: enhancedBool},
	}, nil)
	if got := slices.Sorted(maps.Keys(attrs)); !slices.Equal(got, []string{"plain"}) {
		t.Errorf("attributes = %v, want [plain]", got)
	}
	if len(opts) != 0 || len(secrets) != 0 {
		t.Errorf("options %d, secrets %v, want none", len(opts), secrets)
	}
}

func TestUnitEnhancedSchemaShapes(t *testing.T) {
	t.Parallel()
	attrs, opts, secrets := buildEnhancedSchema([]enhancedProperty{
		{Path: "Doc", Type: enhancedObject},
		{Path: "Doc.Inner", Type: enhancedObject},
		{Path: "Doc.Inner.Size", Type: enhancedInt, Default: "3"},
		{Path: "Doc.Mode", Type: enhancedString, Enum: []string{"a", "b"}},
		{Path: "Rules", Type: enhancedObjectList},
		{Path: "Rules.Kind", Type: enhancedString, Enum: []string{"x", "y"}},
		{Path: "Rules.Ids", Type: enhancedIntList},
		{Path: "Rules.Look", Type: enhancedObject},
		{Path: "Rules.Look.Gap", Type: enhancedFloat},
		{Path: "Style", Type: enhancedString, Default: "\"a`b\""},
		{Path: "Token", Type: enhancedString, Secret: true},
	}, map[string]enhancedOverride{"Rules.Kind": {Name: "category", StringValidators: []validator.String{stringvalidator.LengthAtLeast(1)}}})

	doc := mustAttr[schema.SingleNestedAttribute](t, attrs, "doc")
	if !doc.Optional || !doc.Computed || len(doc.PlanModifiers) != 1 || !strings.Contains(doc.Description, "left out keep their current values") {
		t.Errorf("doc = %#v", doc)
	}
	inner := mustAttr[schema.SingleNestedAttribute](t, doc.Attributes, "inner")
	if len(inner.PlanModifiers) != 1 || !strings.Contains(inner.Description, "plugin default when Terraform creates") {
		t.Errorf("doc.inner = %#v", inner)
	}
	if size := mustAttr[schema.Int64Attribute](t, inner.Attributes, "size"); len(size.PlanModifiers) != 1 || !strings.Contains(size.Description, "Plugin default: `3`.") {
		t.Errorf("doc.inner.size = %#v", size)
	}
	if mode := mustAttr[schema.StringAttribute](t, doc.Attributes, "mode"); len(mode.PlanModifiers) != 1 || len(mode.Validators) != 1 {
		t.Errorf("doc.mode = %#v", mode)
	}

	rules := mustAttr[schema.ListNestedAttribute](t, attrs, "rules")
	if len(rules.PlanModifiers) != 1 || !strings.Contains(rules.Description, "Terraform owns each configured element") {
		t.Errorf("rules = %#v", rules)
	}
	elem := rules.NestedObject.Attributes
	if kind := mustAttr[schema.StringAttribute](t, elem, "category"); kind.PlanModifiers != nil || len(kind.Validators) != 2 {
		t.Errorf("rules.category = %#v", kind)
	}
	if ids := mustAttr[schema.ListAttribute](t, elem, "ids"); ids.PlanModifiers != nil || !ids.Computed {
		t.Errorf("rules.ids = %#v", ids)
	}
	look := mustAttr[schema.SingleNestedAttribute](t, elem, "look")
	if look.PlanModifiers != nil || mustAttr[schema.Float64Attribute](t, look.Attributes, "gap").PlanModifiers != nil {
		t.Errorf("rules.look = %#v", look)
	}
	if style := mustAttr[schema.StringAttribute](t, attrs, "style"); !strings.Contains(style.MarkdownDescription, "Plugin default: `` \"a`b\" ``.") {
		t.Errorf("style description = %q", style.MarkdownDescription)
	}
	if wo := mustAttr[schema.StringAttribute](t, attrs, "token_wo"); !strings.Contains(wo.Description, "Requires Terraform 1.11 or later.") {
		t.Errorf("token_wo description = %q", wo.Description)
	}
	if !slices.Equal(secrets, []enhancedSecret{{Key: "Token", Name: "token"}}) {
		t.Errorf("secrets = %v", secrets)
	}

	attrs["id"] = schema.StringAttribute{Computed: true}
	b, err := wire.Bind(schema.Schema{Attributes: attrs}, "Test", append(opts, wire.Identity("id"))...)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range b.Fields {
		if f.Name != "rules" {
			continue
		}
		for _, e := range f.Elem.Fields {
			if e.Name == "category" && strings.Join(e.KeyPath, ".") != "Kind" {
				t.Errorf("renamed rules.category maps to %v, want Kind", e.KeyPath)
			}
		}
	}
	if _, err := b.Document("Doc"); err != nil {
		t.Error(err)
	}
	if _, err := b.Document("Doc", "Inner"); err == nil {
		t.Error("Doc.Inner is a Document, want it rebuilt")
	}
}

func TestUnitEnhancedSchemaBinds(t *testing.T) {
	t.Parallel()
	attrs, opts, secrets := enhancedSchema()
	for _, n := range []string{"id", "plugin_id"} {
		if _, ok := attrs[n]; ok {
			t.Fatalf("a setting takes the reserved name %s", n)
		}
	}
	isSecretAttr := map[string]bool{}
	for _, s := range secrets {
		isSecretAttr[s.Name+woSuffix], isSecretAttr[s.Name+woVersionSuffix] = true, true
	}
	for n := range attrs {
		if !isSecretAttr[n] && (strings.HasSuffix(n, woSuffix) || strings.HasSuffix(n, woVersionSuffix)) {
			t.Errorf("setting %s ends like a write-only attribute", n)
		}
	}
	walkEnhancedAttributes(attrs, "", func(p string, a schema.Attribute) {
		if strings.Contains(a.GetDescription(), "JellyfinSecurity") || strings.Contains(a.GetMarkdownDescription(), "JellyfinSecurity") {
			t.Errorf("%s description names JellyfinSecurity", p)
		}
	})

	attrs["id"] = schema.StringAttribute{Computed: true}
	attrs["plugin_id"] = schema.StringAttribute{Required: true}
	s := schema.Schema{Attributes: attrs}
	if diags := s.ValidateImplementation(t.Context()); diags.HasError() {
		t.Fatalf("schema: %v", diags)
	}
	b, err := wire.Bind(s, "JellyfinEnhanced", append(opts, wire.Identity("id", "plugin_id"))...)
	if err != nil {
		t.Fatal(err)
	}
	documents := 0
	for _, p := range enhancedProperties {
		if p.Type != enhancedObject || strings.Contains(p.Path, ".") || enhancedOverrides[p.Path].Exclude != "" {
			continue
		}
		documents++
		if _, err := b.Document(p.Path); err != nil {
			t.Errorf("root object %s: %v", p.Path, err)
		}
	}
	if documents == 0 {
		t.Error("the table has no root objects")
	}
}

func TestUnitEnhancedDefaultSentence(t *testing.T) {
	t.Parallel()
	for def, want := range map[string]string{
		"":                                  "",
		"null":                              "",
		`""`:                                "",
		"1500":                              " Plugin default: `1500`.",
		`"bottom-right"`:                    " Plugin default: `\"bottom-right\"`.",
		"\"``x\"":                           " Plugin default: ``` \"``x\" ```.",
		`"` + strings.Repeat("x", 90) + `"`: " Plugin default: see the plugin.",
	} {
		if got := enhancedDefaultSentence(def); got != want {
			t.Errorf("enhancedDefaultSentence(%q) = %q, want %q", def, got, want)
		}
	}
}

func mustAttr[T schema.Attribute](t *testing.T, attrs map[string]schema.Attribute, name string) T {
	t.Helper()
	a, ok := attrs[name].(T)
	if !ok {
		t.Fatalf("%s = %T", name, attrs[name])
	}
	return a
}

func walkEnhancedAttributes(attrs map[string]schema.Attribute, prefix string, fn func(string, schema.Attribute)) {
	for n, a := range attrs {
		p := prefix + n
		fn(p, a)
		switch na := a.(type) {
		case schema.SingleNestedAttribute:
			walkEnhancedAttributes(na.Attributes, p+".", fn)
		case schema.ListNestedAttribute:
			walkEnhancedAttributes(na.NestedObject.Attributes, p+".", fn)
		}
	}
}
