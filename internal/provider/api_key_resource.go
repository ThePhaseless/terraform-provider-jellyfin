// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

var (
	_ resource.Resource                = &APIKeyResource{}
	_ resource.ResourceWithImportState = &APIKeyResource{}
)

// NewAPIKeyResource creates a new API key resource.
func NewAPIKeyResource() resource.Resource {
	return &APIKeyResource{}
}

// APIKeyResource defines the resource implementation.
type APIKeyResource struct {
	client *client.Client
}

// APIKeyResourceModel describes the resource data model.
type APIKeyResourceModel struct {
	ID                types.String `tfsdk:"id"`
	AppName           types.String `tfsdk:"app_name"`
	AccessToken       types.String `tfsdk:"access_token"`
	StoreAccessToken  types.Bool   `tfsdk:"store_access_token"`
	AccessTokenSHA256 types.String `tfsdk:"access_token_sha256"`
}

func (r *APIKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (r *APIKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages an API key in Jellyfin. API keys provide authentication tokens for " +
			"external applications to access the Jellyfin API.",
		MarkdownDescription: "Manages an API key in Jellyfin. API keys provide authentication tokens for " +
			"external applications to access the Jellyfin API.",
		Attributes: map[string]schema.Attribute{
			"app_name": schema.StringAttribute{
				Description:         "The application name for the API key. Defaults to Terraform.",
				MarkdownDescription: "The application name for the API key. Defaults to `Terraform`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("Terraform"),
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			// No UseStateForUnknown: store_access_token, the only in-place change, changes this value.
			"id": schema.StringAttribute{
				Description:         "The access token, or sha256:<access_token_sha256> when store_access_token is false.",
				MarkdownDescription: "The access token, or `sha256:<access_token_sha256>` when `store_access_token` is false.",
				Computed:            true,
				Sensitive:           true,
			},
			// No UseStateForUnknown: store_access_token, the only in-place change, changes this value.
			"access_token": schema.StringAttribute{
				Description:         "The generated access token (API key). Null when store_access_token is false.",
				MarkdownDescription: "The generated access token (API key). Null when `store_access_token` is false.",
				Computed:            true,
				Sensitive:           true,
			},
			"store_access_token": schema.BoolAttribute{
				Description: "Whether state keeps the access token. Defaults to true. Set to false to keep only " +
					"access_token_sha256 in state and read the token with the jellyfin_api_key ephemeral resource. " +
					"Changing it updates the key in place and keeps its token.",
				MarkdownDescription: "Whether state keeps the access token. Defaults to `true`. Set to `false` to keep only " +
					"`access_token_sha256` in state and read the token with the `jellyfin_api_key` ephemeral resource. " +
					"Changing it updates the key in place and keeps its token.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"access_token_sha256": schema.StringAttribute{
				Description:         "The hex SHA-256 of the access token. It identifies the key without revealing the token.",
				MarkdownDescription: "The hex SHA-256 of the access token. It identifies the key without revealing the token.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
		},
	}
}

func (r *APIKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, "Resource", &resp.Diagnostics)
}

func (r *APIKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data APIKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Jellyfin does not return the new key, so Create diffs the listings before
	// and after; a concurrent Create would pollute that diff.
	apiKeyCreateMu.Lock()
	defer apiKeyCreateMu.Unlock()

	before, err := r.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list API keys before creation", err.Error())
		return
	}

	if err := r.client.CreateAPIKey(ctx, data.AppName.ValueString()); err != nil {
		resp.Diagnostics.AddError("Failed to create API key", err.Error())
		return
	}

	after, err := r.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list API keys after creation", err.Error())
		return
	}

	newKey := createdAPIKey(before, after, data.AppName.ValueString())
	if newKey == nil {
		resp.Diagnostics.AddError("Failed to find created API key", "The newly created API key was not found in the server response.")
		return
	}

	data.setKey(*newKey)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// apiKeyCreateMu serializes the creates of this provider, each of which finds
// the key it made by comparing the keys listed before and after.
var apiKeyCreateMu sync.Mutex

// createdAPIKey returns the key after lists and before does not: the one
// named appName, else the only new one, else nil.
func createdAPIKey(before, after []client.APIKey, appName string) *client.APIKey {
	existing := make(map[string]bool, len(before))
	for _, k := range before {
		existing[k.AccessToken] = true
	}
	var created []*client.APIKey
	for i := range after {
		if existing[after[i].AccessToken] {
			continue
		}
		if after[i].AppName == appName {
			return &after[i]
		}
		created = append(created, &after[i])
	}
	if len(created) == 1 {
		return created[0]
	}
	return nil
}

// accessTokenSHA256 returns the hex SHA-256 of token, the only identifier
// of a key that is not secret (Jellyfin lists every key with Id 0).
func accessTokenSHA256(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// apiKeyBySHA256 returns the key whose token hashes to hash, or nil.
func apiKeyBySHA256(keys []client.APIKey, hash string) *client.APIKey {
	if i := slices.IndexFunc(keys, func(k client.APIKey) bool { return accessTokenSHA256(k.AccessToken) == hash }); i >= 0 {
		return &keys[i]
	}
	return nil
}

// apiKeysNamed returns the keys whose app name is name.
func apiKeysNamed(keys []client.APIKey, name string) []*client.APIKey {
	var named []*client.APIKey
	for i := range keys {
		if keys[i].AppName == name {
			named = append(named, &keys[i])
		}
	}
	return named
}

// stateSHA256 returns the hash in state, or the hash of the token in state
// from 0.9.0 and earlier, which has none.
func (m APIKeyResourceModel) stateSHA256() string {
	if !m.AccessTokenSHA256.IsNull() {
		return m.AccessTokenSHA256.ValueString()
	}
	return accessTokenSHA256(m.AccessToken.ValueString())
}

// setKey writes key into m; the token stays out unless store_access_token is true.
func (m *APIKeyResourceModel) setKey(key client.APIKey) {
	if m.StoreAccessToken.IsNull() {
		// null in state from 0.9.0 and earlier and on import: the default.
		m.StoreAccessToken = types.BoolValue(true)
	}
	hash := accessTokenSHA256(key.AccessToken)
	m.AppName = types.StringValue(key.AppName)
	m.AccessTokenSHA256 = types.StringValue(hash)
	if m.StoreAccessToken.ValueBool() {
		m.AccessToken = types.StringValue(key.AccessToken)
		m.ID = types.StringValue(key.AccessToken)
	} else {
		m.AccessToken = types.StringNull()
		m.ID = types.StringValue("sha256:" + hash)
	}
}

func (r *APIKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data APIKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	keys, err := r.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read API keys", err.Error())
		return
	}

	key := apiKeyBySHA256(keys, data.stateSHA256())
	if key == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	data.setKey(*key)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Update changes only store_access_token in place; the key and its token stay.
func (r *APIKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state APIKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	keys, err := r.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list API keys", err.Error())
		return
	}

	key := apiKeyBySHA256(keys, state.stateSHA256())
	if key == nil {
		resp.Diagnostics.AddError("API key not found",
			"The API key in state is no longer on the Jellyfin server. Refresh to remove it from state, then apply to create it again.")
		return
	}
	plan.setKey(*key)

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *APIKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data APIKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	keys, err := r.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list API keys", err.Error())
		return
	}

	key := apiKeyBySHA256(keys, data.stateSHA256())
	if key == nil {
		return // already gone
	}
	if err := r.client.DeleteAPIKey(ctx, key.AccessToken); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete API key", err.Error())
	}
}

// ImportState takes the access token of the key, its sha256:<hex> ID or, when
// no key matches either, its app name. A key imported by its sha256: ID keeps
// its token out of state.
func (r *APIKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	keys, err := r.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list API keys", err.Error())
		return
	}

	key, problem := importedAPIKey(keys, req.ID)
	if key == nil {
		resp.Diagnostics.AddError("Failed to import API key", problem)
		return
	}

	data := APIKeyResourceModel{StoreAccessToken: types.BoolValue(!strings.HasPrefix(req.ID, "sha256:"))}
	data.setKey(*key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// importedAPIKey returns the key whose access token or sha256: ID is id, else
// the only key whose app name is id. Without one it returns nil and what is
// wrong, which never contains an access token.
func importedAPIKey(keys []client.APIKey, id string) (*client.APIKey, string) {
	if i := slices.IndexFunc(keys, func(k client.APIKey) bool {
		return k.AccessToken == id || "sha256:"+accessTokenSHA256(k.AccessToken) == id
	}); i >= 0 {
		return &keys[i], ""
	}

	named := apiKeysNamed(keys, id)
	switch len(named) {
	case 0:
		return nil, fmt.Sprintf("No API key has %q as its access token, sha256: ID or app name.", id)
	case 1:
		return named[0], ""
	default:
		return nil, fmt.Sprintf("%d API keys have the app name %q. Import one of them by its sha256: ID or access token.", len(named), id)
	}
}
