// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccAPIKeyResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "jellyfin_api_key" "test" {
  app_name = "terraform-test-key"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("jellyfin_api_key.test", "app_name", "terraform-test-key"),
					resource.TestCheckResourceAttrSet("jellyfin_api_key.test", "access_token"),
				),
			},
			{
				ResourceName:                         "jellyfin_api_key.test",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "access_token",
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["jellyfin_api_key.test"]
					if !ok {
						return "", fmt.Errorf("resource not found: jellyfin_api_key.test")
					}
					return rs.Primary.Attributes["access_token"], nil
				},
				ImportStateVerifyIgnore: []string{"access_token"},
			},
			{
				ResourceName:                         "jellyfin_api_key.test",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "access_token",
				ImportStateId:                        "terraform-test-key",
			},
		},
	})
}

func TestAccAPIKeyResourceDefaultAppName(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "jellyfin_api_key" "test" {}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("jellyfin_api_key.test", "app_name", "Terraform"),
					resource.TestCheckResourceAttrSet("jellyfin_api_key.test", "access_token"),
				),
			},
		},
	})
}

func testAccAPIKeyConfig(store bool) string {
	return fmt.Sprintf(`
resource "jellyfin_api_key" "test" {
  app_name           = "terraform-test-key-hashed"
  store_access_token = %t
}
`, store)
}

// testAccCheckAPIKeyAttrs runs check on the state attributes of jellyfin_api_key.test.
func testAccCheckAPIKeyAttrs(check func(attrs map[string]string) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources["jellyfin_api_key.test"]
		if !ok {
			return fmt.Errorf("resource not found: jellyfin_api_key.test")
		}
		return check(rs.Primary.Attributes)
	}
}

func TestAccAPIKeyResourceWithoutStoredToken(t *testing.T) {
	const name = "jellyfin_api_key.test"
	// Each step adds its hash; all must be the same, so the key is kept.
	sameHash := statecheck.CompareValue(compare.ValuesSame())

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAPIKeyConfig(false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(name, "access_token"),
					resource.TestCheckResourceAttr(name, "store_access_token", "false"),
					resource.TestMatchResourceAttr(name, "access_token_sha256", regexp.MustCompile(`^[0-9a-f]{64}$`)),
					testAccCheckAPIKeyAttrs(func(a map[string]string) error {
						if a["id"] != "sha256:"+a["access_token_sha256"] {
							return fmt.Errorf("id is not sha256:<access_token_sha256>")
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameHash.AddStateValue(name, tfjsonpath.New("access_token_sha256"))},
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources[name]
					if !ok {
						return "", fmt.Errorf("resource not found: %s", name)
					}
					return rs.Primary.Attributes["id"], nil
				},
			},
			{
				Config: testAccAPIKeyConfig(true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(name, "access_token"),
					testAccCheckAPIKeyAttrs(func(a map[string]string) error {
						if accessTokenSHA256(a["access_token"]) != a["access_token_sha256"] {
							return fmt.Errorf("access_token does not hash to access_token_sha256")
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameHash.AddStateValue(name, tfjsonpath.New("access_token_sha256"))},
			},
			{
				Config: testAccAPIKeyConfig(false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check:             resource.TestCheckNoResourceAttr(name, "access_token"),
				ConfigStateChecks: []statecheck.StateCheck{sameHash.AddStateValue(name, tfjsonpath.New("access_token_sha256"))},
			},
		},
	})
}
