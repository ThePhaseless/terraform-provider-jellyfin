// Copyright IBM Corp. 2021, 2025
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

var _ ephemeral.EphemeralResourceWithConfigure = &APIKeyEphemeralResource{}

// NewAPIKeyEphemeralResource creates a new API key ephemeral resource.
func NewAPIKeyEphemeralResource() ephemeral.EphemeralResource {
	return &APIKeyEphemeralResource{}
}

// APIKeyEphemeralResource reads the token of an existing API key. It needs no
// Renew or Close: a key does not expire, and opening one creates nothing.
type APIKeyEphemeralResource struct {
	client *client.Client
}

// APIKeyEphemeralResourceModel describes the ephemeral resource data model.
type APIKeyEphemeralResourceModel struct {
	AccessTokenSHA256 types.String `tfsdk:"access_token_sha256"`
	AppName           types.String `tfsdk:"app_name"`
	AccessToken       types.String `tfsdk:"access_token"`
}

func (e *APIKeyEphemeralResource) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (e *APIKeyEphemeralResource) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	const description = "Reads the access token of an existing Jellyfin API key without writing it to plan or state. " +
		"Requires Terraform 1.10 or later."
	resp.Schema = schema.Schema{
		Description:         description,
		MarkdownDescription: description,
		Attributes: map[string]schema.Attribute{
			"access_token_sha256": schema.StringAttribute{
				Description:         "The access_token_sha256 of the key to read, as jellyfin_api_key exports it. Set this or app_name.",
				MarkdownDescription: "The `access_token_sha256` of the key to read, as `jellyfin_api_key` exports it. Set this or `app_name`.",
				Optional:            true,
				Computed:            true,
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("app_name")),
				},
			},
			"app_name": schema.StringAttribute{
				Description:         "The app name of the key to read, when no other key has it. Set this or access_token_sha256.",
				MarkdownDescription: "The app name of the key to read, when no other key has it. Set this or `access_token_sha256`.",
				Optional:            true,
				Computed:            true,
			},
			"access_token": schema.StringAttribute{
				Description:         "The key's access token. Terraform never writes it to plan or state.",
				MarkdownDescription: "The key's access token. Terraform never writes it to plan or state.",
				Computed:            true,
				Sensitive:           true,
			},
		},
	}
}

func (e *APIKeyEphemeralResource) Configure(_ context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	e.client = configuredClient(req.ProviderData, "Ephemeral Resource", &resp.Diagnostics)
}

func (e *APIKeyEphemeralResource) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var data APIKeyEphemeralResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	keys, err := e.client.GetAPIKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list API keys", err.Error())
		return
	}

	// The problems never contain a token.
	var key *client.APIKey
	var problem string
	if !data.AccessTokenSHA256.IsNull() {
		if key = apiKeyBySHA256(keys, data.AccessTokenSHA256.ValueString()); key == nil {
			problem = fmt.Sprintf("No API key has the access token SHA-256 %q.", data.AccessTokenSHA256.ValueString())
		}
	} else {
		switch named := apiKeysNamed(keys, data.AppName.ValueString()); len(named) {
		case 0:
			problem = fmt.Sprintf("No API key has the app name %q.", data.AppName.ValueString())
		case 1:
			key = named[0]
		default:
			problem = fmt.Sprintf("%d API keys have the app name %q. Read one of them by its access_token_sha256.", len(named), data.AppName.ValueString())
		}
	}
	if key == nil {
		resp.Diagnostics.AddError("Failed to read API key", problem)
		return
	}

	data.AccessToken = types.StringValue(key.AccessToken)
	data.AccessTokenSHA256 = types.StringValue(accessTokenSHA256(key.AccessToken))
	data.AppName = types.StringValue(key.AppName)
	resp.Diagnostics.Append(resp.Result.Set(ctx, &data)...)
}
