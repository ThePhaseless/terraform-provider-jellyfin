// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

// installedPluginEntry returns the entry of plugin pluginID that
// jellyfin_plugin reads, the newest GET /Plugins lists other than one Jellyfin
// deletes at the next restart, and whether there is one.
func installedPluginEntry(ctx context.Context, c *client.Client, pluginID string) (client.InstalledPlugin, bool, error) {
	plugins, err := c.GetInstalledPlugins(ctx)
	if err != nil {
		return client.InstalledPlugin{}, false, err
	}
	p, found := selectInstalledPlugin(plugins, pluginID, "", "")
	return p, found, nil
}

// requirePluginLoaded reports, unless Jellyfin has plugin pluginID, named
// displayName in messages, installed and can load it, why its configuration
// cannot be written, and otherwise returns its version: that of the entry
// installedPluginEntry selects, or, when Jellyfin does not load that one, of
// another entry it lists as Active, whose build it has loaded.
func requirePluginLoaded(ctx context.Context, c *client.Client, pluginID, displayName string, diags *diag.Diagnostics) (version string, ok bool) {
	plugins, err := c.GetInstalledPlugins(ctx)
	if err != nil {
		diags.AddError("Failed to check installed plugins", err.Error())
		return "", false
	}
	p, found := selectInstalledPlugin(plugins, pluginID, "", "")
	if found && (p.Status == pluginStatusDisabled || p.Status == pluginStatusNotSupported || p.Status == pluginStatusMalfunctioned) {
		for _, listed := range plugins {
			if listed.Status == pluginStatusActive && normalizeGUID(listed.ID) == normalizeGUID(pluginID) {
				p = listed
				break
			}
		}
	}
	switch {
	case !found:
		diags.AddError(
			displayName+" plugin not installed",
			fmt.Sprintf("%s plugin %s is not installed on the server. Register the plugin repository and install the plugin before managing its configuration, for example with the jellyfin_plugin_repository and jellyfin_plugin resources.", displayName, pluginID),
		)
	case p.Status == pluginStatusDisabled:
		diags.AddError(displayName+" plugin not loaded", fmt.Sprintf(
			"Jellyfin lists %s plugin %s at %s with the status Disabled, so it does not load the plugin or apply its configuration. "+
				"Enable the plugin on the Plugins page of the Jellyfin dashboard and restart the server before managing its configuration.", displayName, pluginID, p.Version))
	case p.Status == pluginStatusNotSupported:
		diags.AddError(displayName+" plugin not loaded", fmt.Sprintf(
			"Jellyfin lists %s plugin %s at %s with the status NotSupported: it targets another Jellyfin version than this server runs, so Jellyfin does not load it. "+
				"Install a build for this server, for example with a jellyfin_plugin whose version is supported, and restart the server.", displayName, pluginID, p.Version))
	case p.Status == pluginStatusMalfunctioned:
		diags.AddError(displayName+" plugin not loaded", fmt.Sprintf(
			"Jellyfin lists %s plugin %s at %s with the status Malfunctioned: Jellyfin failed to load it, and the server log names the error. "+
				"Reinstall the plugin or install another version, and restart the server.", displayName, pluginID, p.Version))
	default:
		return p.Version, true
	}
	return "", false
}
