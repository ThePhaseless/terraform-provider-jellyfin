// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/wire"
)

const (
	enhancedPluginName    = "Jellyfin Enhanced"
	enhancedPluginRepoURL = "https://raw.githubusercontent.com/n00bcodr/Jellyfin-Enhanced/main/manifest.json"
)

func TestAccEnhancedPluginConfigurationResource(t *testing.T) {
	testAccEnhancedPluginPreCheck(t)
	c := testAccInstallEnhancedPlugin(t)
	testAccPutBackEnhancedPluginConfiguration(t, c)

	// A sibling the configuration leaves out of tag_group_caps must survive
	// the writes, since a root object is merged into the one served.
	if err := updateEnhancedPluginConfiguration(t.Context(), c, func(doc map[string]any) {
		doc["TagGroupCaps"] = map[string]any{"Genre": 3}
	}); err != nil {
		t.Fatalf("setting TagGroupCaps.Genre: %v", err)
	}

	const name = "jellyfin_enhanced_plugin_configuration.test"
	dashFreeID := normalizeGUID(enhancedPluginID)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				Config: testAccEnhancedPluginConfigurationConfig(dashFreeID, 2500, "k1", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "id", dashFreeID),
					resource.TestCheckResourceAttr(name, "toast_duration", "2500"),
					resource.TestCheckResourceAttr(name, "elsewhere_enabled", "false"),
					resource.TestCheckResourceAttr(name, "elsewhere_custom_branding_text", "Terraform"),
					resource.TestCheckResourceAttr(name, "custom_tag_rules.#", "1"),
					resource.TestCheckResourceAttr(name, "custom_tag_rules.0.match", "tag"),
					resource.TestCheckResourceAttr(name, "custom_tag_rules.0.value", "tf-acc"),
					resource.TestCheckResourceAttr(name, "tag_group_caps.quality", "2"),
					resource.TestCheckResourceAttr(name, "tag_group_caps.genre", "3"),
					resource.TestCheckResourceAttr(name, "tmdb_api_key_wo_version", "1"),
					resource.TestCheckNoResourceAttr(name, "tmdb_api_key_wo"),
					resource.TestCheckNoResourceAttr(name, "tmdb_api_key"),
					testAccCheckEnhancedPluginServes(t, map[string]any{
						"TMDB_API_KEY": "k1",
						"TagGroupCaps": map[string]any{"Genre": 3, "Quality": 2},
					}),
				),
			},
			// A new write-only value is not sent until its version changes.
			{
				Config: testAccEnhancedPluginConfigurationConfig(dashFreeID, 3000, "k-unsent", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "toast_duration", "3000"),
					resource.TestCheckResourceAttr(name, "tag_group_caps.genre", "3"),
					testAccCheckEnhancedPluginServes(t, map[string]any{
						"TMDB_API_KEY":  "k1",
						"ToastDuration": 3000,
						"TagGroupCaps":  map[string]any{"Genre": 3, "Quality": 2},
					}),
				),
			},
			{
				Config: testAccEnhancedPluginConfigurationConfig(dashFreeID, 3000, "k2", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "tmdb_api_key_wo_version", "2"),
					testAccCheckEnhancedPluginServes(t, map[string]any{"TMDB_API_KEY": "k2"}),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     dashFreeID,
				ImportStateVerify: true,
				// An import cannot read the version back.
				ImportStateVerifyIgnore: []string{"tmdb_api_key_wo_version"},
			},
		},
	})
}

func testAccEnhancedPluginConfigurationConfig(pluginID string, toastDuration int, tmdbKey string, tmdbKeyVersion int) string {
	return fmt.Sprintf(`
resource "jellyfin_enhanced_plugin_configuration" "test" {
  plugin_id = %q

  toast_duration                 = %d
  elsewhere_enabled              = false
  elsewhere_custom_branding_text = "Terraform"

  custom_tag_rules = [{
    match = "tag"
    value = "tf-acc"
    label = "TF"
  }]

  tag_group_caps = {
    quality = 2
  }

  tmdb_api_key_wo         = %q
  tmdb_api_key_wo_version = %d
}
`, pluginID, toastDuration, tmdbKey, tmdbKeyVersion)
}

// testAccCheckEnhancedPluginServes checks that the configuration the plugin
// serves holds want, key by key; a nested object is checked only for the keys
// it names.
func testAccCheckEnhancedPluginServes(t *testing.T, want map[string]any) resource.TestCheckFunc {
	t.Helper()
	return func(*terraform.State) error {
		// The provider's sign-in has signed out every earlier client.
		raw, err := testAccClient(t).GetPluginConfiguration(t.Context(), enhancedPluginID)
		if err != nil {
			return fmt.Errorf("reading the Jellyfin Enhanced configuration: %w", err)
		}
		var served map[string]any
		if err := json.Unmarshal([]byte(raw), &served); err != nil {
			return fmt.Errorf("parsing the Jellyfin Enhanced configuration: %w", err)
		}
		return servedHolds("", served, want)
	}
}

func servedHolds(prefix string, served, want map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if nested, ok := want[key].(map[string]any); ok {
			got, ok := served[key].(map[string]any)
			if !ok {
				return fmt.Errorf("the plugin serves %s%s as %v, want an object", prefix, key, served[key])
			}
			if err := servedHolds(prefix+key+".", got, nested); err != nil {
				return err
			}
			continue
		}
		// JSON numbers decode as float64, so compare encodings.
		got, _ := json.Marshal(served[key])
		exp, _ := json.Marshal(want[key])
		if string(got) != string(exp) {
			return fmt.Errorf("the plugin serves %s%s = %s, want %s", prefix, key, got, exp)
		}
	}
	return nil
}

// updateEnhancedPluginConfiguration rewrites the served configuration with
// edit: a save replaces the whole document, so it starts from the served one.
func updateEnhancedPluginConfiguration(ctx context.Context, c *client.Client, edit func(map[string]any)) error {
	raw, err := c.GetPluginConfiguration(ctx, enhancedPluginID)
	if err != nil {
		return err
	}
	var doc map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	edit(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return c.UpdatePluginConfiguration(ctx, enhancedPluginID, string(out))
}

// TestAccEnhancedPluginWireKeysMatchThePlugin checks the Jellyfin Enhanced
// binding against the configuration the supported plugin build serves, as
// TestAccWireKeysMatchTheServer does for Jellyfin's own objects. It also
// checks the other way round: every key the plugin serves at the root is
// bound, a write-only secret, or left out on purpose, so a setting the
// generated table misses fails here. A write must keep every key the plugin
// serves, as the JSON type it serves.
func TestAccEnhancedPluginWireKeysMatchThePlugin(t *testing.T) {
	testAccEnhancedPluginPreCheck(t)
	c := testAccInstallEnhancedPlugin(t)
	testAccPutBackEnhancedPluginConfiguration(t, c)
	ctx := t.Context()

	b := mustWire(t, enhancedPluginWire)
	_, _, secrets := enhancedSchema()
	objects := map[string]wire.Object{}
	for _, o := range b.Objects() {
		objects[o.KeyPath] = o
	}

	probe := enhancedPluginProbe(objects, "")
	for _, s := range secrets {
		probe[s.Key] = "1"
	}
	raw, err := json.Marshal(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.UpdatePluginConfiguration(ctx, enhancedPluginID, string(raw)); err != nil {
		t.Fatalf("writing the probe configuration: %v", err)
	}
	served, err := c.GetPluginConfiguration(ctx, enhancedPluginID)
	if err != nil {
		t.Fatalf("reading the probe configuration back: %v", err)
	}
	shape, err := reduceSecurityPluginPayload(served)
	if err != nil {
		t.Fatalf("reducing the served configuration: %v", err)
	}
	keys, err := payloadShapeObjects(shape)
	if err != nil {
		t.Fatal(err)
	}

	// The probe gave every bound key a value, so one served null or empty was
	// dropped by the plugin and would match any kind below.
	for _, line := range shape {
		keyPath, typ, _ := strings.Cut(line, ": ")
		if typ != "null" && typ != "array" {
			continue
		}
		parent, key := "", keyPath
		if i := strings.LastIndex(keyPath, "."); i >= 0 {
			parent, key = keyPath[:i], keyPath[i+1:]
		}
		if _, bound := objects[parent].Keys[key]; bound {
			t.Errorf("the plugin serves %s as %s after the probe set it, so its kind cannot be checked: give it a value the plugin keeps in enhancedProbeSamples", keyPath, typ)
		}
	}

	for _, o := range b.Objects() {
		served, ok := keys[o.KeyPath]
		if !ok {
			t.Errorf("the plugin serves no object at %s", wireObjectName(b.Object, o.KeyPath))
			continue
		}
		for _, problem := range compareWireObject(o, served) {
			t.Errorf("%s in %s", problem, wireObjectName(b.Object, o.KeyPath))
		}
	}

	known := enhancedLeftOutKeys()
	for _, s := range secrets {
		if _, ok := keys[""][s.Key]; !ok {
			t.Errorf("the plugin does not serve %s, which %s_wo writes", s.Key, s.Name)
		}
		known[s.Key] = true
	}
	for _, key := range slices.Sorted(maps.Keys(keys[""])) {
		if _, bound := objects[""].Keys[key]; !bound && !known[key] {
			t.Errorf("the plugin serves %s, which no attribute binds and no override leaves out; regenerate the settings table with go generate", key)
		}
	}

	checkEnhancedPluginWriteKeepsShape(t, b, shape)
}

// enhancedProbeSamples holds a value the plugin keeps for keys it rewrites or
// drops when given the generic probe value, by key path as wire.Object
// spells it. A dropped value fails the test as "key X is not a property the
// server has".
var enhancedProbeSamples = map[string]any{
	// CustomTagRuleSet.Normalize drops a rule of another match and an icon
	// outside CustomTagRuleSet.Icons, and the plugin does not serve a null.
	"CustomTagRules[].Match": "tag",
	"CustomTagRules[].Icon":  "star",
}

// enhancedPluginProbe builds the object at keyPath with a value for every key
// the binding writes there: false, 1, "1", a one-entry list, or one element
// built the same way for a list of objects.
func enhancedPluginProbe(objects map[string]wire.Object, keyPath string) map[string]any {
	out := map[string]any{}
	for key, kind := range objects[keyPath].Keys {
		at := key
		if keyPath != "" {
			at = keyPath + "." + key
		}
		if v, ok := enhancedProbeSamples[at]; ok {
			out[key] = v
			continue
		}
		switch kind {
		case "boolean":
			out[key] = false
		case "integer", "number":
			out[key] = 1
		case "string":
			out[key] = "1"
		case "[]string":
			out[key] = []any{"1"}
		case "[]integer":
			out[key] = []any{1}
		case "object":
			out[key] = enhancedPluginProbe(objects, at)
		case "[]object":
			out[key] = []any{enhancedPluginProbe(objects, at+"[]")}
		}
	}
	return out
}

// enhancedLeftOutKeys returns the root keys the schema leaves out on purpose:
// excluded by an override, of a type with no attribute, or a secret that
// cannot be write-only.
func enhancedLeftOutKeys() map[string]bool {
	out := map[string]bool{}
	for _, p := range enhancedProperties {
		if strings.Contains(p.Path, ".") {
			continue
		}
		o := enhancedOverrides[p.Path]
		secret := o.Secret == enhancedSecretYes || p.Secret && o.Secret != enhancedSecretNo
		if o.Exclude != "" || p.Type == enhancedUnsupported || secret && p.Type != enhancedString {
			out[p.Path] = true
		}
	}
	return out
}

// checkEnhancedPluginWriteKeepsShape reads a payload holding a value for every
// line of shape and writes it back over itself: every served key must be kept,
// and every value must go out as the JSON type the plugin serves.
func checkEnhancedPluginWriteKeepsShape(t *testing.T, b *wire.Binding, shape []string) {
	t.Helper()
	payload, err := securityPluginPayloadFromShape(shape)
	if err != nil {
		t.Fatalf("building a payload from the served shape: %v", err)
	}
	data := readWire[types.Object](t, b, payload)

	written, err := parseJSONObject(payload)
	if err != nil {
		t.Fatalf("parsing payload: %v", err)
	}
	if d := b.OverlayModel(t.Context(), written, &data); d.HasError() {
		t.Fatalf("overlay: %v", d.Errors())
	}
	raw, err := json.Marshal(written)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reduceSecurityPluginPayload(string(raw))
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	for _, line := range linesNotIn(shape, got) {
		t.Errorf("served %q is not written back by the resource", line)
	}
	for _, line := range linesNotIn(got, shape) {
		t.Errorf("resource writes %q, which the plugin does not serve", line)
	}
}

// Destroying jellyfin_plugin uninstalls Jellyfin Enhanced, so this stays after
// the tests above that need it loaded. With version unset, jellyfin_plugin
// installs the supported release, or adopts it when the tests above installed
// it; the repository comes from the jellyfin_plugin_repository the same
// configuration creates.
func TestAccEnhancedPluginSupportedVersion(t *testing.T) {
	testAccEnhancedPluginPreCheck(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "jellyfin_plugin_repository" "enhanced" {
  name = "tf-acc-jellyfin-enhanced"
  url  = %q
}

resource "jellyfin_plugin" "test" {
  name       = %q
  repository = jellyfin_plugin_repository.enhanced
}
`, enhancedPluginRepoURL, enhancedPluginName),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "id", normalizeGUID(enhancedPluginID)),
					resource.TestCheckResourceAttrWith("jellyfin_plugin.test", "installed_version", func(v string) error {
						installer := &PluginResource{client: testAccClient(t)}
						build, err := installer.resolvePluginVersion(t.Context(), enhancedPluginName, types.StringValue(pluginVersionSupported), new(diag.Diagnostics))
						if err != nil {
							return fmt.Errorf("resolving the supported Jellyfin Enhanced build: %w", err)
						}
						if v != build || !samePluginVersion(v, supportedEnhancedPluginVersion()) {
							return fmt.Errorf("installed_version is %s, want the supported build %s (%s)", v, build, supportedEnhancedPluginVersion())
						}
						return nil
					}),
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "repository.name", "tf-acc-jellyfin-enhanced"),
				),
			},
		},
	})
}

func testAccEnhancedPluginPreCheck(t *testing.T) {
	t.Helper()
	testAccRestartPreCheck(t, "tests that install the Jellyfin Enhanced plugin and restart the server")
}

// testAccInstallEnhancedPlugin installs the supported Jellyfin Enhanced build
// as testAccInstallPlugin does.
func testAccInstallEnhancedPlugin(t *testing.T) *client.Client {
	t.Helper()
	return testAccInstallPlugin(t, "Jellyfin Enhanced", enhancedPluginRepoURL, enhancedPluginName, enhancedPluginID)
}

// testAccPutBackEnhancedPluginConfiguration reads the Jellyfin Enhanced
// configuration through c and puts it back when the test ends, through a fresh
// client, since the provider's sign-in has signed c out by then.
func testAccPutBackEnhancedPluginConfiguration(t *testing.T, c *client.Client) {
	t.Helper()

	original, err := c.GetPluginConfiguration(t.Context(), enhancedPluginID)
	if err != nil {
		t.Fatalf("reading the Jellyfin Enhanced configuration: %v", err)
	}
	t.Cleanup(func() {
		if err := testAccClient(t).UpdatePluginConfiguration(context.WithoutCancel(t.Context()), enhancedPluginID, original); err != nil {
			t.Errorf("putting back the Jellyfin Enhanced configuration: %v", err)
		}
	})
}
