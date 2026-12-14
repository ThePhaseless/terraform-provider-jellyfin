// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/wire"
)

const enhancedPluginID = "f69e946a-4b3c-4e9a-8f0a-8d7c1b2c4d9b"

// enhancedPluginIDPattern takes both spellings samePluginGUIDPlanModifier
// treats as equal, so no other plugin's configuration gets these keys.
var enhancedPluginIDPattern = regexp.MustCompile(`^(?i:f69e946a-?4b3c-?4e9a-?8f0a-?8d7c1b2c4d9b)$`)

var (
	_ resource.Resource                = &EnhancedPluginConfigurationResource{}
	_ resource.ResourceWithImportState = &EnhancedPluginConfigurationResource{}
	_ wireBound                        = &EnhancedPluginConfigurationResource{}
)

// EnhancedPluginConfigurationResource manages the Jellyfin Enhanced plugin
// configuration. Its attributes exist only at runtime, built from the
// generated settings table, so its model is a types.Object.
type EnhancedPluginConfigurationResource struct {
	client *client.Client
}

var enhancedPluginWire = sync.OnceValues(func() (*wire.Binding, error) {
	_, opts, _ := enhancedSchema()
	return wire.Bind(schemaOf(&EnhancedPluginConfigurationResource{}), "JellyfinEnhanced",
		append([]wire.Option{wire.Identity("id", "plugin_id")}, opts...)...)
})

func (r *EnhancedPluginConfigurationResource) Wire() (*wire.Binding, error) {
	return enhancedPluginWire()
}

// NewEnhancedPluginConfigurationResource creates a new Jellyfin Enhanced plugin configuration resource.
func NewEnhancedPluginConfigurationResource() resource.Resource {
	return &EnhancedPluginConfigurationResource{}
}

func (r *EnhancedPluginConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_enhanced_plugin_configuration"
}

func (r *EnhancedPluginConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs, _, _ := enhancedSchema()
	pluginID := pluginIDAttribute()
	pluginID.Validators = append(pluginID.Validators, stringvalidator.RegexMatches(enhancedPluginIDPattern,
		"must be the Jellyfin Enhanced plugin ID "+enhancedPluginID+", with or without dashes"))
	attrs["plugin_id"] = pluginID
	attrs["id"] = schema.StringAttribute{
		Description:         "The plugin configuration resource identifier.",
		MarkdownDescription: "The plugin configuration resource identifier.",
		Computed:            true,
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
		},
	}
	desc := "Manages the Jellyfin Enhanced plugin configuration with typed attributes generated from the plugin's source, release " +
		supportedEnhancedPluginVersion() + ". The plugin must be installed and loaded. " +
		"Each setting left out keeps the value the plugin has. " +
		"Credentials are write-only `*_wo` attributes, sent on create and whenever their `*_wo_version` changes, so they never reach the plan or state. " +
		"The plugin rewrites some values on save, such as day counts it clamps and custom tag rules it trims, so configure them as it stores them. " +
		"Unset fields of a list element, or of an object inside another object, take the plugin default."
	resp.Schema = schema.Schema{
		Description:         desc,
		MarkdownDescription: desc,
		Attributes:          attrs,
	}
}

func (r *EnhancedPluginConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, "Resource", &resp.Diagnostics)
}

func (r *EnhancedPluginConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Config, req.Plan, nil, &resp.State, &resp.Diagnostics)
}

func (r *EnhancedPluginConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	diags := &resp.Diagnostics
	var obj types.Object
	var pluginID types.String
	diags.Append(req.State.Get(ctx, &obj)...)
	diags.Append(req.State.GetAttribute(ctx, path.Root("plugin_id"), &pluginID)...)
	if diags.HasError() {
		return
	}
	b := wireBinding(diags, enhancedPluginWire)
	if b == nil {
		return
	}
	doc := r.document(pluginID.ValueString())
	doc.gone = resp.State.RemoveResource
	if !doc.read(ctx, b, &obj, diags) || diags.HasError() {
		return
	}
	diags.Append(resp.State.Set(ctx, obj)...)
	diags.Append(resp.State.SetAttribute(ctx, path.Root("id"), pluginID)...)
	if diags.HasError() {
		return
	}

	// Only a warning: a plugin Jellyfin cannot list now still has a
	// configuration to read.
	if p, found, err := installedPluginEntry(ctx, r.client, enhancedPluginID); err == nil && found {
		warnIfEnhancedNewerThanSupported(p.Version, diags)
	}
}

func (r *EnhancedPluginConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Config, req.Plan, &req.State, &resp.State, &resp.Diagnostics)
}

func (r *EnhancedPluginConfigurationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// Plugin configuration cannot truly be deleted.
}

func (r *EnhancedPluginConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("plugin_id"), req, resp)
}

func warnIfEnhancedNewerThanSupported(version string, diags *diag.Diagnostics) {
	if detail, ok := versionNewerWarning("Jellyfin Enhanced plugin", pluginRelease(version), pluginRelease(supportedEnhancedPluginVersion())); ok {
		diags.AddWarning("Jellyfin Enhanced plugin version newer than supported", detail)
	}
}

// apply writes plan, sending the write-only values in config whose version
// differs from prior, the state before an update, which is nil on create.
func (r *EnhancedPluginConfigurationResource) apply(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, prior, state *tfsdk.State, diags *diag.Diagnostics) {
	var obj types.Object
	var pluginID types.String
	diags.Append(plan.Get(ctx, &obj)...)
	diags.Append(plan.GetAttribute(ctx, path.Root("plugin_id"), &pluginID)...)
	if diags.HasError() {
		return
	}
	version, ok := requirePluginLoaded(ctx, r.client, enhancedPluginID, "Jellyfin Enhanced", diags)
	if !ok {
		return
	}
	_, _, secrets := enhancedSchema()
	doc := r.document(pluginID.ValueString())
	doc.patch = enhancedPluginPatch(ctx, config, prior, secrets, diags)
	if diags.HasError() {
		return
	}
	b := wireBinding(diags, enhancedPluginWire)
	if b == nil || !doc.write(ctx, b, &obj, diags) {
		return
	}
	diags.Append(state.Set(ctx, obj)...)
	diags.Append(state.SetAttribute(ctx, path.Root("id"), pluginID)...)
	if diags.HasError() {
		return
	}
	warnIfEnhancedNewerThanSupported(version, diags)
}

// enhancedPluginPatch returns the document patch that sends each secret whose
// write-only value woSends picks from config under its key. A secret it does
// not send keeps the value the plugin served.
func enhancedPluginPatch(ctx context.Context, config tfsdk.Config, prior *tfsdk.State, secrets []enhancedSecret, diags *diag.Diagnostics) func(context.Context, map[string]json.RawMessage, map[string]json.RawMessage) diag.Diagnostics {
	creating := prior == nil || prior.Raw.IsNull()
	set := map[string]json.RawMessage{}
	for _, s := range secrets {
		cfg, was := woVersions(ctx, config, prior, s.Name+woVersionSuffix, diags)
		if !woSends(cfg, was, creating) {
			continue
		}
		var v types.String
		diags.Append(config.GetAttribute(ctx, path.Root(s.Name+woSuffix), &v)...)
		raw, d := marshalJSON(v.ValueString())
		diags.Append(d...)
		set[s.Key] = raw
	}
	return func(_ context.Context, _, doc map[string]json.RawMessage) diag.Diagnostics {
		maps.Copy(doc, set)
		return nil
	}
}

func (r *EnhancedPluginConfigurationResource) document(pluginID string) document {
	return document{
		what: "Jellyfin Enhanced plugin configuration",
		get: func(ctx context.Context) (string, error) {
			return r.client.GetPluginConfiguration(ctx, pluginID)
		},
		put: func(ctx context.Context, raw string) error {
			return r.client.UpdatePluginConfiguration(ctx, pluginID, raw)
		},
	}
}
