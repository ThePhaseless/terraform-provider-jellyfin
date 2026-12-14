// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
)

var (
	_ provider.Provider                       = &JellyfinProvider{}
	_ provider.ProviderWithEphemeralResources = &JellyfinProvider{}
)

// Jellyfin can answer 503 briefly after the HTTP port opens while startup tasks finish.
const (
	startupStatusRetries = 30
	startupStatusDelay   = time.Second
)

// JellyfinProvider defines the provider implementation.
type JellyfinProvider struct {
	version string
}

// JellyfinProviderModel describes the provider data model.
type JellyfinProviderModel struct {
	Endpoint types.String `tfsdk:"endpoint"`
	APIKey   types.String `tfsdk:"api_key"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

func (p *JellyfinProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "jellyfin"
	resp.Version = p.version
}

func (p *JellyfinProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	const description = "The Jellyfin provider allows you to manage a Jellyfin media server instance. " +
		"It manages users, API keys, libraries, plugin repositories, plugins, plugin configuration " +
		"(with typed settings for the JellyfinSecurity and Jellyfin Enhanced plugins), scheduled task triggers, server restarts, " +
		"and the system, encoding, networking, branding, Live TV, and metadata configuration. " +
		"It reads server information through the jellyfin_system_info data source, " +
		"and it completes the initial setup of a fresh server."
	setting := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			Description:         desc,
			MarkdownDescription: desc,
			Optional:            true,
			Validators: []validator.String{
				stringvalidator.LengthAtLeast(1),
			},
		}
	}
	secret := func(desc string) schema.StringAttribute {
		a := setting(desc)
		a.Sensitive = true
		return a
	}
	resp.Schema = schema.Schema{
		Description:         description,
		MarkdownDescription: description,
		Attributes: map[string]schema.Attribute{
			"endpoint": setting("The URL of the Jellyfin server (e.g., `http://localhost:8096`). " +
				"Can also be set via the `JELLYFIN_ENDPOINT` environment variable."),
			"api_key": secret("The API key for authenticating with the Jellyfin server. " +
				"Can also be set via the `JELLYFIN_API_KEY` environment variable. " +
				"Use username and password instead when bootstrapping a new server."),
			"username": setting("Username for authenticating with the Jellyfin server and creating the initial admin during bootstrap. " +
				"Can also be set via the `JELLYFIN_USERNAME` environment variable."),
			"password": secret("Password for authenticating with the Jellyfin server and creating the initial admin during bootstrap. " +
				"Can also be set via the `JELLYFIN_PASSWORD` environment variable."),
		},
	}
}

func (p *JellyfinProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data JellyfinProviderModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A value unknown until apply, such as the address of a server the same
	// apply creates, must not fall back to the environment, which may name
	// another server.
	if unknown := unknownAttributes(data); len(unknown) > 0 {
		if req.ClientCapabilities.DeferralAllowed {
			resp.Deferred = &provider.Deferred{Reason: provider.DeferredReasonProviderConfigUnknown}
			return
		}
		for _, name := range unknown {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown Jellyfin provider configuration",
				fmt.Sprintf("The provider's %s is unknown until apply, so the provider cannot connect to Jellyfin to plan. Apply the resources it depends on first, for example with -target, or set it to a value known at plan time.", name))
		}
		return
	}

	endpoint := configuredOrEnv(data.Endpoint, "JELLYFIN_ENDPOINT")
	apiKey := configuredOrEnv(data.APIKey, "JELLYFIN_API_KEY")
	username := configuredOrEnv(data.Username, "JELLYFIN_USERNAME")
	password := configuredOrEnv(data.Password, "JELLYFIN_PASSWORD")

	if endpoint == "" {
		resp.Diagnostics.AddError(
			"Missing Jellyfin Endpoint",
			"The provider cannot create the Jellyfin API client because the endpoint is missing. "+
				"Set the endpoint in the provider configuration or via the JELLYFIN_ENDPOINT environment variable.",
		)
		return
	}

	c, info, err := configureClient(ctx, endpoint, apiKey, username, password)
	if err != nil {
		resp.Diagnostics.AddError(
			"Jellyfin Configuration Failed",
			err.Error(),
		)
		return
	}

	if info != nil {
		if summary, detail, ok := jellyfinVersionWarning(info.Version, supportedJellyfinVersion()); ok {
			resp.Diagnostics.AddWarning(summary, detail)
		}
	}

	resp.DataSourceData = c
	resp.ResourceData = c
	resp.EphemeralResourceData = c
}

func configuredOrEnv(v types.String, env string) string {
	if v.IsNull() {
		return os.Getenv(env)
	}
	return v.ValueString()
}

func unknownAttributes(data JellyfinProviderModel) []string {
	var unknown []string
	for name, v := range map[string]types.String{"endpoint": data.Endpoint, "api_key": data.APIKey, "username": data.Username, "password": data.Password} {
		if v.IsUnknown() {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	return unknown
}

func configureClient(ctx context.Context, endpoint, apiKey, username, password string) (*client.Client, *client.PublicSystemInfo, error) {
	c := client.NewClient(endpoint, apiKey)

	info, err := getPublicSystemInfo(ctx, c)
	if err != nil {
		return nil, nil, fmt.Errorf("checking Jellyfin startup status: %w", err)
	}

	if !info.StartupWizardCompleted {
		if username == "" || password == "" {
			return nil, nil, errors.New("jellyfin has not been bootstrapped yet; set username and password in the provider configuration or via JELLYFIN_USERNAME and JELLYFIN_PASSWORD so the initial admin user can be created")
		}

		if err := c.UpdateStartupConfiguration(ctx, &client.StartupConfiguration{
			UICulture:                 "en-US",
			MetadataCountryCode:       "US",
			PreferredMetadataLanguage: "en",
		}); err != nil {
			return nil, nil, err
		}
		if _, err := c.GetFirstUser(ctx); err != nil {
			return nil, nil, err
		}
		if err := c.SetStartupUser(ctx, username, password); err != nil {
			return nil, nil, err
		}
		if err := c.CompleteStartupWizard(ctx); err != nil {
			return nil, nil, err
		}

		authenticated, err := authenticateClient(ctx, c, username, password)
		return authenticated, info, err
	}

	if apiKey != "" {
		return c, info, nil
	}

	if username == "" && password == "" {
		return nil, nil, errors.New("set api_key or username and password in the provider configuration, or via JELLYFIN_API_KEY or JELLYFIN_USERNAME and JELLYFIN_PASSWORD")
	}

	authenticated, err := authenticateClient(ctx, c, username, password)
	return authenticated, info, err
}

func getPublicSystemInfo(ctx context.Context, c *client.Client) (*client.PublicSystemInfo, error) {
	var lastErr error
	for range startupStatusRetries {
		info, err := c.GetPublicSystemInfo(ctx)
		if err == nil {
			return info, nil
		}

		var httpErr *client.HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
			return nil, err
		}
		lastErr = err

		if err := pause(ctx, startupStatusDelay); err != nil {
			return nil, err
		}
	}

	return nil, lastErr
}

func authenticateClient(ctx context.Context, c *client.Client, username, password string) (*client.Client, error) {
	if username == "" {
		return nil, errors.New("missing Jellyfin username; set it in the provider configuration or via JELLYFIN_USERNAME")
	}
	if password == "" {
		return nil, errors.New("missing Jellyfin password; set it in the provider configuration or via JELLYFIN_PASSWORD")
	}

	authResult, err := c.AuthenticateByName(ctx, username, password)
	if err != nil {
		return nil, fmt.Errorf("authenticating with Jellyfin: %w", err)
	}
	c.APIKey = authResult.AccessToken
	return c, nil
}

func (p *JellyfinProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewUserResource,
		NewLibraryResource,
		NewPluginRepositoryResource,
		NewPluginResource,
		NewPluginConfigurationResource,
		NewJellyfinSecurityPluginConfigurationResource,
		NewEnhancedPluginConfigurationResource,
		NewSystemConfigurationResource,
		NewEncodingConfigurationResource,
		NewNetworkingConfigurationResource,
		NewBrandingConfigurationResource,
		NewScheduledTaskResource,
		NewLiveTVConfigurationResource,
		NewMetadataConfigurationResource,
		NewAPIKeyResource,
		NewRestartResource,
	}
}

func (p *JellyfinProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewSystemInfoDataSource,
	}
}

func (p *JellyfinProvider) EphemeralResources(_ context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		NewAPIKeyEphemeralResource,
	}
}

// New creates a new provider factory function.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &JellyfinProvider{
			version: version,
		}
	}
}
