// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

const mirrorRepoURL = "https://mirror.example/manifest.json"

// repository takes exactly what a jellyfin_plugin_repository holds, all of it
// required, and nothing on it replaces the plugin. planPluginFor runs
// ModifyPlan alone, so only this test sees attribute plan modifiers.
func TestUnitPluginRepositoryTakesTheRepositoryResource(t *testing.T) {
	repository, ok := schemaOf(NewPluginResource()).Attributes["repository"].(schema.SingleNestedAttribute)
	if !ok {
		t.Fatal("repository is not a schema.SingleNestedAttribute")
	}
	if !repository.Required {
		t.Error("repository is not required")
	}
	if len(repository.PlanModifiers) != 0 {
		t.Errorf("repository has plan modifiers %v, want none", repository.PlanModifiers)
	}

	want := schemaOf(NewPluginRepositoryResource()).Attributes
	if len(repository.Attributes) != len(want) {
		t.Errorf("repository has %d attributes, jellyfin_plugin_repository %d", len(repository.Attributes), len(want))
	}
	for name, w := range want {
		got, ok := repository.Attributes[name]
		if !ok {
			t.Errorf("repository has no %s", name)
			continue
		}
		if !got.IsRequired() {
			t.Errorf("repository.%s is not required", name)
		}
		switch a := got.(type) {
		case schema.StringAttribute:
			if len(a.PlanModifiers) != 0 {
				t.Errorf("repository.%s has plan modifiers %v, want none", name, a.PlanModifiers)
			}
		case schema.BoolAttribute:
			if len(a.PlanModifiers) != 0 {
				t.Errorf("repository.%s has plan modifiers %v, want none", name, a.PlanModifiers)
			}
		default:
			t.Errorf("repository.%s is a %T, want a string or bool attribute", name, got)
		}
		if !got.GetType().Equal(w.GetType()) {
			t.Errorf("repository.%s is %s, jellyfin_plugin_repository has %s", name, got.GetType(), w.GetType())
		}
	}
}

// Jellyfin records no install source, so another repository, or a disabled
// one, only changes state.
func TestUnitPluginRepositoryChangeUpdatesInPlace(t *testing.T) {
	for name, enabled := range map[string]bool{"enabled mirror": true, "disabled mirror": false} {
		t.Run(name, func(t *testing.T) {
			r := newFakePluginResource(t, &fakePluginServer{packages: bookshelfPackage("13.0.0.0")})
			state := installedBookshelf("13.0.0.0", "13.0.0.0")
			plan := state
			plan.Repository = repositoryObject("Mirror", mirrorRepoURL, enabled)

			resp := modifyPluginPlan(t, r, state, plan)

			if resp.Diagnostics.HasError() {
				t.Fatalf("errors = %v", resp.Diagnostics.Errors())
			}
			if len(resp.RequiresReplace) != 0 {
				t.Errorf("plan replaces the plugin for %v", resp.RequiresReplace)
			}
		})
	}
}

func TestUnitPluginCreateInstallsFromTheRepositoryURL(t *testing.T) {
	fake := &fakePluginServer{packages: bookshelfPackage("13.0.0.0"), installID: bookshelfID}
	r := newFakePluginResource(t, fake)
	plan := plannedBookshelf("13.0.0.0")
	plan.Repository = repositoryObject("Mirror", mirrorRepoURL, true)

	resp := createPlugin(t, r, plan)

	if resp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", resp.Diagnostics.Errors())
	}
	fake.mu.Lock()
	got := fake.installRepositoryURL
	fake.mu.Unlock()
	if got != mirrorRepoURL {
		t.Errorf("installed from %q, want %q", got, mirrorRepoURL)
	}
	if state := pluginModel(t, resp.State); !state.Repository.Equal(plan.Repository) {
		t.Errorf("state repository = %v, want %v", state.Repository, plan.Repository)
	}
}

// Read fills a null repository, as import and state from releases with
// repository_url leave it, with the first enabled registered repository that
// has the URL the catalog lists for the installed version.
func TestUnitPluginReadResolvesTheRepository(t *testing.T) {
	registered := []client.PluginRepository{
		{Name: "Other", URL: "https://other.example/manifest.json", Enabled: true},
		{Name: "Disabled", URL: stableRepoURL},
		{Name: "A", URL: stableRepoURL, Enabled: true},
		{Name: "B", URL: stableRepoURL, Enabled: true},
	}
	held := repositoryObject("X", mirrorRepoURL, true)

	cases := []struct {
		name         string
		packages     []client.PackageInfo
		repositories []client.PluginRepository
		state        types.Object
		want         types.Object
	}{
		{"catalog lists the installed version", bookshelfPackage("13.0.0.0"), registered, types.ObjectNull(pluginRepositoryAttrTypes), repositoryObject("A", stableRepoURL, true)},
		{"catalog lists another version", bookshelfPackage("12.0.0.0"), registered, types.ObjectNull(pluginRepositoryAttrTypes), types.ObjectNull(pluginRepositoryAttrTypes)},
		{"no repository has the URL", bookshelfPackage("13.0.0.0"), registered[:2], types.ObjectNull(pluginRepositoryAttrTypes), types.ObjectNull(pluginRepositoryAttrTypes)},
		{"state holds a repository", bookshelfPackage("13.0.0.0"), registered, held, held},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := &fakePluginServer{
				plugins:              []client.InstalledPlugin{bookshelfAt("13.0.0.0", "Active")},
				packages:             c.packages,
				repositories:         c.repositories,
				pluginUpdateTriggers: updatesOn,
			}
			state := installedBookshelf("13.0.0.0", "13.0.0.0")
			state.Repository = c.state

			read := readPlugin(t, newFakePluginResource(t, fake), state)

			if read.Diagnostics.HasError() {
				t.Fatalf("Read: %v", read.Diagnostics.Errors())
			}
			if got := pluginModel(t, read.State).Repository; !got.Equal(c.want) {
				t.Errorf("repository = %v, want %v", got, c.want)
			}
		})
	}
}

// Releases before repository existed wrote repository_url, which the upgrade
// drops at the same schema version, leaving repository null for Read to fill.
func TestUnitPluginStateWithRepositoryURLUpgrades(t *testing.T) {
	ctx := t.Context()
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}

	resp, err := srv.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{
		TypeName: "jellyfin_plugin",
		Version:  0,
		RawState: &tfprotov6.RawState{JSON: []byte(`{"id":"` + bookshelfID + `","name":"Bookshelf","version":"13.0.0.0","installed_version":"13.0.0.0","status":"Active","repository_url":"` + stableRepoURL + `"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("UpgradeResourceState: %s: %s", d.Summary, d.Detail)
		}
	}

	upgraded, err := resp.UpgradedState.Unmarshal(schemaOf(NewPluginResource()).Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	var attrs map[string]tftypes.Value
	if err := upgraded.As(&attrs); err != nil {
		t.Fatal(err)
	}
	if !attrs["repository"].IsNull() {
		t.Errorf("repository = %v, want null", attrs["repository"])
	}
	for name, want := range map[string]string{"id": bookshelfID, "name": "Bookshelf", "version": "13.0.0.0"} {
		var got string
		if err := attrs[name].As(&got); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", name, got, err, want)
		}
	}
}
