// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

var v050 = map[string]resource.ExternalProvider{
	"jellyfin": {Source: providerSource, VersionConstraint: "0.5.0"},
}

// testAccPluginUpdatesDefaultTriggers are the triggers Jellyfin gives its
// PluginUpdates task, as testAccRestorePluginUpdateTriggers sets them.
const testAccPluginUpdatesDefaultTriggers = `[
    { type = "StartupTrigger" },
    { type = "IntervalTrigger", interval_ticks = 864000000000 },
  ]`

// testAccPluginUpdatesConfig manages the PluginUpdates task with triggers
// and pins the named plugin at version. repository is the plugin's whole
// repository line. taskExtra and pluginExtra are added to the body of each
// resource, such as a depends_on.
func testAccPluginUpdatesConfig(triggers, taskExtra, name, version, repository, pluginExtra string) string {
	return fmt.Sprintf(`
resource "jellyfin_scheduled_task" "plugin_updates" {
  key      = "PluginUpdates"
  triggers = %s
  %s
}

resource "jellyfin_plugin" "test" {
  name    = %q
  version = %q
  %s
  %s
}
`, triggers, taskExtra, name, version, repository, pluginExtra)
}

const (
	testAccTaskDependsOnPlugin = "depends_on = [jellyfin_plugin.test]"
	testAccPluginDependsOnTask = "depends_on = [jellyfin_scheduled_task.plugin_updates]"
)

// TestAccPluginResourceTurningUpdatesOffNeedsDependsOn turns automatic plugin
// updates off while the pinned version is older than the one the task
// installed, which changes the plugin's plan from keeping it to reinstalling
// the pinned version. A task that depends on the plugin is planned after it,
// so the plan fails; with depends_on the other way round it plans the
// reinstall, and one apply removes the triggers and reinstalls the plugin.
func TestAccPluginResourceTurningUpdatesOffNeedsDependsOn(t *testing.T) {
	pkg := testAccFindUninstalledPackage(t, stableRepoURL, 2)
	older, newer := pkg.Versions[1].Version, pkg.Versions[0].Version
	repo := "repository = " + testAccStableRepositoryHCL(t)
	testAccRestorePluginUpdateTriggers(t)
	on := testAccPluginUpdatesConfig(testAccPluginUpdatesDefaultTriggers, testAccTaskDependsOnPlugin, pkg.Name, older, repo, "")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckPluginNotListed(t, pkg.Name),
		Steps: []resource.TestStep{
			{
				Config: on,
				Check:  resource.TestCheckResourceAttr("jellyfin_plugin.test", "installed_version", older),
			},
			{
				PreConfig: func() { testAccUpdatePluginAsTheTaskWould(t, pkg.Name, older, newer) },
				Config:    on,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr("jellyfin_plugin.test", "installed_version", newer),
			},
			{
				Config:      testAccPluginUpdatesConfig("[]", testAccTaskDependsOnPlugin, pkg.Name, older, repo, ""),
				ExpectError: regexp.MustCompile(`Update Plugins schedule planned after the plugins it affects`),
			},
			{
				Config: testAccPluginUpdatesConfig("[]", "", pkg.Name, older, repo, testAccPluginDependsOnTask),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("jellyfin_scheduled_task.plugin_updates", plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction("jellyfin_plugin.test", plancheck.ResourceActionReplace),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("jellyfin_scheduled_task.plugin_updates", "triggers.#", "0"),
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "version", older),
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "installed_version", older),
					testAccCheckPluginListedOnlyAt(t, pkg.Name, older),
				),
			},
		},
	})
}

// TestAccPluginResourceUnknownUpdateScheduleCountsAsOn plans triggers unknown
// until apply for a plugin that depends on the task and that the task
// updated past its pinned version: an unknown schedule counts as on, so the
// plugin is kept, and once the apply sets the triggers on, the next plan is
// empty. The server's triggers are cleared before that plan, so only the
// unknown planned schedule keeps the plugin.
func TestAccPluginResourceUnknownUpdateScheduleCountsAsOn(t *testing.T) {
	pkg := testAccFindUninstalledPackage(t, stableRepoURL, 2)
	older, newer := pkg.Versions[1].Version, pkg.Versions[0].Version
	repo := "repository = " + testAccStableRepositoryHCL(t)
	taskID := testAccRestorePluginUpdateTriggers(t)
	known := testAccPluginUpdatesConfig(testAccPluginUpdatesDefaultTriggers, "", pkg.Name, older, repo, testAccPluginDependsOnTask)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckPluginNotListed(t, pkg.Name),
		Steps: []resource.TestStep{
			{
				Config: known,
			},
			{
				PreConfig: func() { testAccUpdatePluginAsTheTaskWould(t, pkg.Name, older, newer) },
				Config:    known,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				PreConfig: func() {
					if err := testAccClient(t).UpdateScheduledTaskTriggers(t.Context(), taskID, "[]"); err != nil {
						t.Fatalf("clearing the PluginUpdates triggers: %v", err)
					}
				},
				Config: `
resource "terraform_data" "triggers" {
  input = ` + testAccPluginUpdatesDefaultTriggers + `
}
` + testAccPluginUpdatesConfig("terraform_data.triggers.output", "", pkg.Name, older, repo, testAccPluginDependsOnTask),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue("jellyfin_scheduled_task.plugin_updates", tfjsonpath.New("triggers")),
						plancheck.ExpectResourceAction("jellyfin_plugin.test", plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("jellyfin_scheduled_task.plugin_updates", "triggers.#", "2"),
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "version", older),
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "installed_version", newer),
					testAccCheckPluginListedOnlyAt(t, pkg.Name, newer),
				),
			},
		},
	})
}

// TestAccPluginResourceUpgradeFromV050 applies a pinned plugin and the
// PluginUpdates task with 0.5.0, whose state holds no private state, and then
// lets the task update the plugin: this provider counts the version in state
// as pinned and keeps the update, so it plans no change. The empty plan also
// shows that the state 0.5.0 wrote migrates without a replacement: refresh
// resolves the repository the configuration names.
func TestAccPluginResourceUpgradeFromV050(t *testing.T) {
	pkg := testAccFindUninstalledPackage(t, stableRepoURL, 2)
	older, newer := pkg.Versions[1].Version, pkg.Versions[0].Version
	repo := "repository = " + testAccStableRepositoryHCL(t)
	testAccRestorePluginUpdateTriggers(t)
	config := func(repository string) string {
		return testAccPluginUpdatesConfig(testAccPluginUpdatesDefaultTriggers, "", pkg.Name, older, repository, testAccPluginDependsOnTask)
	}
	namespace, _, _ := strings.Cut(providerSource, "/")
	t.Setenv(resource.EnvTfAccProviderNamespace, namespace)

	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckPluginNotListed(t, pkg.Name),
		Steps: []resource.TestStep{
			{
				ExternalProviders: v050,
				// 0.5.0 has no repository argument.
				Config: config(fmt.Sprintf("repository_url = %q", stableRepoURL)),
				Check:  resource.TestCheckResourceAttr("jellyfin_plugin.test", "installed_version", older),
			},
			{
				PreConfig:                func() { testAccUpdatePluginAsTheTaskWould(t, pkg.Name, older, newer) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   config(repo),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "version", older),
					resource.TestCheckResourceAttr("jellyfin_plugin.test", "installed_version", newer),
				),
			},
		},
	})
}
