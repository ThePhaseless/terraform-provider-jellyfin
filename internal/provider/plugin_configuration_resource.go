// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

var (
	_ resource.Resource                   = &PluginConfigurationResource{}
	_ resource.ResourceWithImportState    = &PluginConfigurationResource{}
	_ resource.ResourceWithValidateConfig = &PluginConfigurationResource{}
)

// NewPluginConfigurationResource creates a new plugin configuration resource.
func NewPluginConfigurationResource() resource.Resource {
	return &PluginConfigurationResource{}
}

// PluginConfigurationResource defines the resource implementation.
type PluginConfigurationResource struct {
	client *client.Client
}

// PluginConfigurationResourceModel describes the resource data model.
type PluginConfigurationResourceModel struct {
	ID                     types.String         `tfsdk:"id"`
	PluginID               types.String         `tfsdk:"plugin_id"`
	Configuration          jsontypes.Normalized `tfsdk:"configuration_json"`
	Merge                  types.Bool           `tfsdk:"merge"`
	ConfigurationWO        types.String         `tfsdk:"configuration_json_wo"`
	ConfigurationWOVersion types.Int64          `tfsdk:"configuration_json_wo_version"`
}

func (r *PluginConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_plugin_configuration"
}

func (r *PluginConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages plugin configuration in Jellyfin. Configuration is passed as a JSON string, " +
			"allowing universal support for any plugin settings including SSO-Auth.",
		MarkdownDescription: "Manages plugin configuration in Jellyfin. Configuration is passed as a JSON string, " +
			"allowing universal support for any plugin settings including SSO-Auth.",
		Attributes: map[string]schema.Attribute{
			"plugin_id": pluginIDAttribute(),
			"id": schema.StringAttribute{
				Description:         "The plugin configuration resource identifier.",
				MarkdownDescription: "The plugin configuration resource identifier.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"configuration_json": schema.StringAttribute{
				Description:         configurationJSONDescription,
				MarkdownDescription: configurationJSONDescription,
				Required:            true,
				CustomType:          jsontypes.NormalizedType{},
			},
			"merge": schema.BoolAttribute{
				Description:         mergeDescription,
				MarkdownDescription: mergeDescription,
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"configuration_json_wo": schema.StringAttribute{
				Description:         configurationJSONWODescription,
				MarkdownDescription: configurationJSONWODescription,
				Optional:            true,
				Sensitive:           true,
				WriteOnly:           true,
				Validators:          []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("configuration_json_wo_version"))},
			},
			"configuration_json_wo_version": woVersionAttribute("configuration_json_wo"),
		},
	}
}

const (
	configurationJSONDescription = "The plugin configuration as a JSON string. " +
		"For SSO-Auth, this would include SAML/OIDC configuration. " +
		"This allows universal configuration of any plugin. " +
		"Only the keys it names are compared with what the server holds, so a key added outside Terraform, " +
		"such as an SSO provider added on the plugin's page, plans no change. " +
		"Without `merge`, Jellyfin replaces the plugin's whole configuration with it, so a key it leaves out takes the plugin's default " +
		"and the next update removes keys added outside Terraform; with `merge` they survive. " +
		"It must be a JSON object when `merge` or `configuration_json_wo` is set. " +
		"An import reads every key, including any secret the plugin serves."
	mergeDescription = "When true, each create and update reads the plugin's configuration, sets the keys `configuration_json` " +
		"(and `configuration_json_wo`) name on it object by object, and posts the result, so keys set outside Terraform survive. " +
		"Lists are replaced whole. A key removed from `configuration_json`, or an empty object, leaves the server's value as it is. " +
		"Defaults to false: Jellyfin replaces the whole configuration with `configuration_json`."
	configurationJSONWODescription = "Write-only JSON object merged into `configuration_json`, object by object, on every create and update, " +
		"and never stored in plan or state. Use it for secrets such as an SSO-Auth `OidSecret`. " +
		"It may add keys at any depth, including inside an object `configuration_json` sets, but where both name a key both must hold objects, " +
		"and it may not name a key `configuration_json` sets in another letter case, as Jellyfin reads keys in any case. " +
		"Change `configuration_json_wo_version` to apply a new value; otherwise it is sent again with the next change." +
		woHidesDrift + " Requires Terraform 1.11 or later."
)

func (r *PluginConfigurationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data PluginConfigurationResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// jsonencode of anything unknown is unknown; write checks again at apply.
	if data.Configuration.IsUnknown() || data.Configuration.IsNull() || data.ConfigurationWO.IsUnknown() {
		return
	}
	if _, p, err := postedConfiguration(data.Configuration.ValueString(), data.ConfigurationWO, "{}", data.Merge.ValueBool()); err != nil {
		resp.Diagnostics.AddAttributeError(p, "Invalid plugin configuration", err.Error())
	}
}

func (r *PluginConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, "Resource", &resp.Diagnostics)
}

func (r *PluginConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Config, req.Plan, &resp.Diagnostics, &resp.State)
}

func (r *PluginConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data PluginConfigurationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	configJSON, err := r.client.GetPluginConfiguration(ctx, data.PluginID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read plugin configuration", err.Error())
		return
	}

	// An import has no configuration yet, and reads the whole of it.
	served, err := servedConfiguration(configJSON, data.Configuration.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read plugin configuration", err.Error())
		return
	}

	data.Configuration = jsontypes.NewNormalizedValue(served)
	data.ID = data.PluginID
	// State from 0.9.0 or earlier, or an import, has no merge yet.
	if data.Merge.IsNull() {
		data.Merge = types.BoolValue(false)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *PluginConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, req.Config, req.Plan, &resp.Diagnostics, &resp.State)
}

// write posts the planned configuration, with the write-only value merged in
// and, under merge, merged into the served configuration, and reads back what
// the server keeps of the planned keys.
func (r *PluginConfigurationResource) write(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, diags *diag.Diagnostics, state *tfsdk.State) {
	var data PluginConfigurationResourceModel
	var wo types.String
	diags.Append(plan.Get(ctx, &data)...)
	diags.Append(config.GetAttribute(ctx, path.Root("configuration_json_wo"), &wo)...)
	if diags.HasError() {
		return
	}

	current := ""
	if data.Merge.ValueBool() {
		var err error
		if current, err = r.client.GetPluginConfiguration(ctx, data.PluginID.ValueString()); err != nil {
			diags.AddError("Failed to read plugin configuration", err.Error())
			return
		}
	}
	posted, _, err := postedConfiguration(data.Configuration.ValueString(), wo, current, data.Merge.ValueBool())
	if err != nil {
		diags.AddError("Invalid plugin configuration", err.Error())
		return
	}

	if err := r.client.UpdatePluginConfiguration(ctx, data.PluginID.ValueString(), posted); err != nil {
		diags.AddError("Failed to update plugin configuration", err.Error())
		return
	}

	configJSON, err := r.client.GetPluginConfiguration(ctx, data.PluginID.ValueString())
	if err != nil {
		diags.AddError("Failed to read plugin configuration after update", err.Error())
		return
	}
	served, err := servedConfiguration(configJSON, data.Configuration.ValueString())
	if err != nil {
		diags.AddError("Failed to read plugin configuration after update", err.Error())
		return
	}
	data.Configuration = jsontypes.NewNormalizedValue(served)
	data.ID = data.PluginID

	diags.Append(state.Set(ctx, &data)...)
}

// postedConfiguration returns the configuration to post: configuration with
// the write-only object wo merged in and, when merge is set, the result merged
// into the served configuration. Without either it returns configuration as
// it is. A wo that is set but empty is an error, not unset, so an empty secret
// never posts the configuration without it. The path names the attribute an
// error is about; an error about wo names key paths only, never its values.
func postedConfiguration(configuration string, wo types.String, served string, merge bool) (string, path.Path, error) {
	if wo.IsNull() && !merge {
		return configuration, path.Empty(), nil
	}
	cfgPath, woPath := path.Root("configuration_json"), path.Root("configuration_json_wo")
	doc, err := decodeObject(configuration, "configuration_json")
	if err != nil {
		return "", cfgPath, err
	}
	if !wo.IsNull() {
		w, err := decodeObject(wo.ValueString(), "configuration_json_wo")
		if err != nil {
			return "", woPath, err
		}
		if err := writeOnlyConflict(doc, w, ""); err != nil {
			return "", woPath, err
		}
		mergeObjects(doc, w)
	}
	if merge {
		s, err := decodeObject(served, "the served configuration")
		if err != nil {
			return "", cfgPath, err
		}
		mergeObjects(s, doc)
		doc = s
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return "", cfgPath, err
	}
	return string(b), path.Empty(), nil
}

// decodeObject decodes raw, which must hold one JSON object and nothing after
// it. The error names the input; it quotes the decoder, which can quote a
// character of raw, except for configuration_json_wo.
func decodeObject(raw, name string) (map[string]any, error) {
	v, err := decodeJSON(raw)
	if err == nil && !json.Valid([]byte(raw)) {
		err = fmt.Errorf("unexpected data after the JSON value")
	}
	if err != nil && name != "configuration_json_wo" {
		return nil, fmt.Errorf("%s must be a JSON object: %w", name, err)
	}
	m, ok := v.(map[string]any)
	if err != nil || !ok {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	return m, nil
}

// mergeObjects sets each key of src on dst, merging objects key by key; any
// other value, a list included, replaces the old one whole.
func mergeObjects(dst, src map[string]any) {
	for k, v := range src {
		dm, dok := dst[k].(map[string]any)
		sm, sok := v.(map[string]any)
		if dok && sok {
			mergeObjects(dm, sm)
			continue
		}
		dst[k] = v
	}
}

// writeOnlyConflict reports a key both documents name where either value is
// not an object, as servedConfiguration would read the write-only value back
// into state there. Keys match in any letter case, as Jellyfin binds them, and
// two spellings of one key conflict whatever they hold: both get posted and
// the one sorted last wins on the server.
func writeOnlyConflict(configuration, wo map[string]any, at string) error {
	for _, k := range slices.Sorted(maps.Keys(wo)) {
		for _, ck := range slices.Sorted(maps.Keys(configuration)) {
			if !strings.EqualFold(ck, k) {
				continue
			}
			cm, cok := configuration[ck].(map[string]any)
			wm, wok := wo[k].(map[string]any)
			if ck != k || !cok || !wok {
				return fmt.Errorf("%s is set in both configuration_json and configuration_json_wo, where keys match in any letter case; "+
					"configuration_json_wo may only add keys, including inside objects configuration_json sets, "+
					"so its values are never read back into state", at+k)
			}
			if err := writeOnlyConflict(cm, wm, at+k+"."); err != nil {
				return err
			}
		}
	}
	return nil
}

// servedConfiguration returns the normalized configuration served holds,
// keeping only the keys managed has at each level of its objects, so keys
// configuration_json_wo adds never reach state. Jellyfin
// replaces a plugin's whole configuration with the one posted and serves
// every key back, a key the configuration leaves out with its default, so
// only the keys the configuration names say whether the server kept it. An
// empty managed, as on an import, keeps every key.
func servedConfiguration(served, managed string) (string, error) {
	if managed == "" {
		return normalizeJSON(served)
	}
	servedValue, err := decodeJSON(served)
	if err != nil {
		return "", fmt.Errorf("parsing the served configuration: %w", err)
	}
	managedValue, err := decodeJSON(managed)
	if err != nil {
		return "", fmt.Errorf("parsing the configuration: %w", err)
	}
	kept, err := json.Marshal(keysOf(servedValue, managedValue))
	if err != nil {
		return "", err
	}
	return normalizeJSON(string(kept))
}

func decodeJSON(raw string) (any, error) {
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// keysOf returns served with only the object keys shape has, at any depth,
// following lists of the same length element by element.
func keysOf(served, shape any) any {
	switch s := shape.(type) {
	case map[string]any:
		m, ok := served.(map[string]any)
		if !ok {
			return served
		}
		out := make(map[string]any, len(s))
		for k, v := range s {
			if sv, ok := m[k]; ok {
				out[k] = keysOf(sv, v)
			}
		}
		return out
	case []any:
		l, ok := served.([]any)
		if !ok || len(l) != len(s) {
			return served
		}
		out := make([]any, len(l))
		for i := range l {
			out[i] = keysOf(l[i], s[i])
		}
		return out
	}
	return served
}

func (r *PluginConfigurationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// Plugin configuration cannot truly be deleted — it resets when the plugin is uninstalled.
	// We simply remove it from state.
}

func (r *PluginConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("plugin_id"), req, resp)
}

func pluginIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Description:         "The plugin ID (GUID), with or without dashes. Both spellings name the same plugin, so switching between them plans no change.",
		MarkdownDescription: "The plugin ID (GUID), with or without dashes. Both spellings name the same plugin, so switching between them plans no change.",
		Required:            true,
		Validators:          requiredIdentifierValidators(),
		PlanModifiers: []planmodifier.String{
			samePluginGUIDPlanModifier{},
			stringplanmodifier.RequiresReplace(),
		},
	}
}

// normalizeGUID returns a lowercase, dash-free GUID so that the provider can
// compare IDs regardless of whether Jellyfin returns them as "D" or "N" format.
func normalizeGUID(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "-", ""))
}

// samePluginGUIDPlanModifier plans the state's plugin_id when the configuration
// spells the same GUID another way, so a dashed GUID, as in an import ID, does
// not replace the resource.
type samePluginGUIDPlanModifier struct{}

func (samePluginGUIDPlanModifier) Description(context.Context) string {
	return "Keeps the plugin_id in state when the configuration spells the same GUID another way."
}

func (m samePluginGUIDPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (samePluginGUIDPlanModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	if normalizeGUID(req.PlanValue.ValueString()) == normalizeGUID(req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// normalizeJSON re-encodes JSON to remove insignificant formatting and sort object keys.
func normalizeJSON(raw string) (string, error) {
	normalized, err := normalizeJSONRecursive(json.RawMessage(raw), 0)
	if err != nil {
		return "", fmt.Errorf("parsing JSON for normalization: %w", err)
	}
	return string(normalized), nil
}

const maxJSONNormalizeDepth = 100

func normalizeJSONRecursive(raw json.RawMessage, depth int) (json.RawMessage, error) {
	if depth > maxJSONNormalizeDepth {
		return nil, fmt.Errorf("JSON nesting exceeds maximum depth of %d", maxJSONNormalizeDepth)
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}

	trimmed := bytes.TrimSpace(compact.Bytes())
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty JSON value")
	}

	switch trimmed[0] {
	case '{':
		var object map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &object); err != nil {
			return nil, err
		}
		for key, value := range object {
			normalized, err := normalizeJSONRecursive(value, depth+1)
			if err != nil {
				return nil, err
			}
			object[key] = normalized
		}
		return json.Marshal(object)
	case '[':
		var list []json.RawMessage
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, err
		}
		for i, value := range list {
			normalized, err := normalizeJSONRecursive(value, depth+1)
			if err != nil {
				return nil, err
			}
			list[i] = normalized
		}
		return json.Marshal(list)
	}

	var rawValue json.RawMessage
	if err := json.Unmarshal(trimmed, &rawValue); err != nil {
		return nil, err
	}
	return json.Marshal(rawValue)
}
