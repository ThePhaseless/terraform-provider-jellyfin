// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"errors"
	"maps"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/echoprovider"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// hashesTo passes when the first value is a token whose SHA-256 is the
// second; its error never shows the token.
type hashesTo struct{}

func (hashesTo) CompareValues(values ...any) error {
	token, ok := values[0].(string)
	if !ok || len(values) != 2 || accessTokenSHA256(token) != values[1] {
		return errors.New("the echoed access token does not hash to access_token_sha256")
	}
	return nil
}

const testAccAPIKeyEphemeralKey = `
resource "jellyfin_api_key" "test" {
  app_name           = "terraform-test-ephemeral-key"
  store_access_token = false
}

ephemeral "jellyfin_api_key" "by_hash" {
  access_token_sha256 = jellyfin_api_key.test.access_token_sha256
}
`

func TestAccAPIKeyEphemeralResource(t *testing.T) {
	factories := maps.Clone(testAccProtoV6ProviderFactories)
	factories["echo"] = echoprovider.NewProviderServer()
	data := tfjsonpath.New("data")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_10_0)},
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				// The hash is unknown at plan, so Terraform opens by_hash at apply,
				// after it creates the key.
				Config: testAccAPIKeyEphemeralKey + `
provider "echo" {
  data = { by_hash = ephemeral.jellyfin_api_key.by_hash.access_token }
}

resource "echo" "test" {}
`,
				Check: resource.TestCheckNoResourceAttr("jellyfin_api_key.test", "access_token"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.CompareValuePairs("echo.test", data.AtMapKey("by_hash"),
						"jellyfin_api_key.test", tfjsonpath.New("access_token_sha256"), hashesTo{}),
				},
			},
			{
				// by_name waits for this step: its name is known at plan, so in
				// step 1 Terraform would open it before the key exists. A new echo
				// resource, since echo keeps the data of one it already has.
				Config: testAccAPIKeyEphemeralKey + `
ephemeral "jellyfin_api_key" "by_name" {
  app_name = jellyfin_api_key.test.app_name
}

provider "echo" {
  data = {
    by_hash = ephemeral.jellyfin_api_key.by_hash.access_token
    by_name = ephemeral.jellyfin_api_key.by_name.access_token
  }
}

resource "echo" "test" {}

resource "echo" "by_name" {}
`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.CompareValuePairs("echo.by_name", data.AtMapKey("by_name"),
						"echo.by_name", data.AtMapKey("by_hash"), compare.ValuesSame()),
					statecheck.CompareValuePairs("echo.by_name", data.AtMapKey("by_name"),
						"jellyfin_api_key.test", tfjsonpath.New("access_token_sha256"), hashesTo{}),
				},
			},
		},
	})
}
