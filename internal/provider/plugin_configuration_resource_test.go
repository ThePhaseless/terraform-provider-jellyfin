// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestAccPluginConfigurationResource(t *testing.T) {
	const (
		name = "jellyfin_plugin_configuration.test"
		// MusicBrainz is built in, so always available.
		pluginID = "8c95c4d2e50c4fb0a4f36c06ff0f9a1a"
		dashedID = "8c95c4d2-e50c-4fb0-a4f3-6c06ff0f9a1a"
	)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccMusicBrainzConfigurationConfig(pluginID, 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "plugin_id", pluginID),
					resource.TestCheckResourceAttrSet(name, "configuration_json"),
				),
			},
			{
				ResourceName:                         name,
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "plugin_id",
				ImportStateId:                        pluginID,
				ImportStateVerifyIgnore:              []string{"configuration_json"},
			},
			// Importing by the dashed spelling of the GUID the configuration
			// holds dash-free must not plan a replacement.
			{
				ResourceName:    name,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportStateId:   dashedID,
			},
			// Nor does switching the configuration to that spelling.
			{
				Config: testAccMusicBrainzConfigurationConfig(dashedID, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.TestCheckResourceAttr(name, "plugin_id", pluginID),
			},
			{
				Config: testAccMusicBrainzConfigurationConfig(pluginID, 2),
				Check:  resource.TestCheckResourceAttrSet(name, "configuration_json"),
			},
		},
	})
}

func testAccMusicBrainzConfigurationConfig(pluginID string, rateLimit int) string {
	return fmt.Sprintf(`
resource "jellyfin_plugin_configuration" "test" {
  plugin_id          = %q
  configuration_json = jsonencode({
    Server            = "https://musicbrainz.org"
    RateLimit         = %d
    ReplaceArtistName = false
  })
}
`, pluginID, rateLimit)
}

// musicBrainzPluginID is built in, so always available.
const musicBrainzPluginID = "8c95c4d2e50c4fb0a4f36c06ff0f9a1a"

func TestAccPluginConfigurationResourceMergeAndWriteOnly(t *testing.T) {
	testAccPreCheck(t)
	const name = "jellyfin_plugin_configuration.test"

	// Every server call gets a fresh client: the provider's sign-in signs out
	// clients that share its device ID.
	original, err := testAccClient(t).GetPluginConfiguration(t.Context(), musicBrainzPluginID)
	if err != nil {
		t.Fatalf("reading the MusicBrainz configuration: %v", err)
	}
	t.Cleanup(func() {
		if err := testAccClient(t).UpdatePluginConfiguration(context.WithoutCancel(t.Context()), musicBrainzPluginID, original); err != nil {
			t.Errorf("putting back the MusicBrainz configuration: %v", err)
		}
	})

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					outside := `{"Server":"https://musicbrainz.org","RateLimit":1,"ReplaceArtistName":true}`
					if err := testAccClient(t).UpdatePluginConfiguration(t.Context(), musicBrainzPluginID, outside); err != nil {
						t.Fatalf("writing the outside configuration: %v", err)
					}
				},
				Config: testAccMusicBrainzMergeConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckMusicBrainzServed(t, "ReplaceArtistName", "true"),
					testAccCheckMusicBrainzServed(t, "RateLimit", "2"),
					resource.TestCheckResourceAttr(name, "configuration_json", `{"RateLimit":2}`),
					resource.TestCheckResourceAttr(name, "merge", "true"),
				),
			},
			// Not last, as the post-test destroy runs the last configuration.
			{
				Config:      testAccMusicBrainzMergeConfig(`{ RateLimit = 3 }`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`RateLimit\s+is\s+set\s+in\s+both`),
			},
			{
				Config: testAccMusicBrainzMergeConfig(`{ Server = "https://wo.example.invalid" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckMusicBrainzServed(t, "Server", `"https://wo.example.invalid"`),
					testAccCheckMusicBrainzServed(t, "ReplaceArtistName", "true"),
					resource.TestCheckResourceAttr(name, "configuration_json", `{"RateLimit":2}`),
					resource.TestCheckNoResourceAttr(name, "configuration_json_wo"),
					resource.TestCheckResourceAttr(name, "configuration_json_wo_version", "1"),
				),
			},
		},
	})
}

// testAccCheckMusicBrainzServed checks that the MusicBrainz configuration the
// server serves holds want, as JSON, at key.
func testAccCheckMusicBrainzServed(t *testing.T, key, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		raw, err := testAccClient(t).GetPluginConfiguration(t.Context(), musicBrainzPluginID)
		if err != nil {
			return err
		}
		var served map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &served); err != nil {
			return fmt.Errorf("decoding the MusicBrainz configuration: %w", err)
		}
		if got := string(served[key]); got != want {
			return fmt.Errorf("served %s = %s, want %s", key, got, want)
		}
		return nil
	}
}

// testAccMusicBrainzMergeConfig merges RateLimit 2 into the served MusicBrainz
// configuration, plus the write-only object wo unless it is empty.
func testAccMusicBrainzMergeConfig(wo string) string {
	writeOnly := ""
	if wo != "" {
		writeOnly = fmt.Sprintf(`
  configuration_json_wo         = jsonencode(%s)
  configuration_json_wo_version = 1`, wo)
	}
	return fmt.Sprintf(`
resource "jellyfin_plugin_configuration" "test" {
  plugin_id          = %q
  merge              = true
  configuration_json = jsonencode({ RateLimit = 2 })%s
}
`, musicBrainzPluginID, writeOnly)
}
