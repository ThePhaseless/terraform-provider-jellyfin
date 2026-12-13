// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/client"
	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/wire"
)

const jellyfinSecurityPluginID = "94879a0c-da24-4eb1-aa06-f28b4b9333b1"

// isoDateTimePattern also takes an empty string, which the plugin reads as no
// date-time and then leaves out of its configuration.
var isoDateTimePattern = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})?)?$`)

var (
	_ resource.Resource                = &JellyfinSecurityPluginConfigurationResource{}
	_ resource.ResourceWithImportState = &JellyfinSecurityPluginConfigurationResource{}
	_ resource.ResourceWithModifyPlan  = &JellyfinSecurityPluginConfigurationResource{}
	_ wireBound                        = &JellyfinSecurityPluginConfigurationResource{}
)

// JellyfinSecurityPluginConfigurationResource defines the resource implementation.
type JellyfinSecurityPluginConfigurationResource struct {
	client *client.Client
}

// JellyfinSecurityPluginConfigurationResourceModel describes the resource data model.
type JellyfinSecurityPluginConfigurationResourceModel struct {
	ID                                         types.String `tfsdk:"id"`
	PluginID                                   types.String `tfsdk:"plugin_id"`
	Enabled                                    types.Bool   `tfsdk:"enabled"`
	BlockEmptyPasswordLogin                    types.Bool   `tfsdk:"block_empty_password_login"`
	RequireChallengeIPMatch                    types.Bool   `tfsdk:"require_challenge_ip_match"`
	RegisteredDeviceMaxAgeDays                 types.Int64  `tfsdk:"registered_device_max_age_days"`
	BareDeviceIDBypassEnabled                  types.Bool   `tfsdk:"bare_device_id_bypass_enabled"`
	PairDeviceOnSecondScreenApproval           types.Bool   `tfsdk:"pair_device_on_second_screen_approval"`
	RequireTwoFactorToDisable                  types.Bool   `tfsdk:"require_two_factor_to_disable"`
	SelfServiceStepUpMode                      types.String `tfsdk:"self_service_step_up_mode"`
	StepUpLevel                                types.String `tfsdk:"step_up_level"`
	StepUpWindowSeconds                        types.Int64  `tfsdk:"step_up_window_seconds"`
	AllowIndefiniteTrust                       types.Bool   `tfsdk:"allow_indefinite_trust"`
	HideBuiltinTwoFactorButton                 types.Bool   `tfsdk:"hide_builtin_two_factor_button"`
	HideBuiltinPasskeyButton                   types.Bool   `tfsdk:"hide_builtin_passkey_button"`
	EnforcementScope                           types.String `tfsdk:"enforcement_scope"`
	LanBypassEnabled                           types.Bool   `tfsdk:"lan_bypass_enabled"`
	LanBypassCidrs                             types.List   `tfsdk:"lan_bypass_cidrs"`
	TrustForwardedFor                          types.Bool   `tfsdk:"trust_forwarded_for"`
	TrustedProxyCidrs                          types.List   `tfsdk:"trusted_proxy_cidrs"`
	EmailOtpEnabled                            types.Bool   `tfsdk:"email_otp_enabled"`
	HibpEnabled                                types.Bool   `tfsdk:"hibp_enabled"`
	EmailOTPTTLSeconds                         types.Int64  `tfsdk:"email_otp_ttl_seconds"`
	ChallengeTokenTTLSeconds                   types.Int64  `tfsdk:"challenge_token_ttl_seconds"`
	PairingCodeTTLSeconds                      types.Int64  `tfsdk:"pairing_code_ttl_seconds"`
	MaxFailedAttempts                          types.Int64  `tfsdk:"max_failed_attempts"`
	LockoutDurationMinutes                     types.Int64  `tfsdk:"lockout_duration_minutes"`
	ExemptAdministratorsFromLockout            types.Bool   `tfsdk:"exempt_administrators_from_lockout"`
	DisablePasswordLogin                       types.Bool   `tfsdk:"disable_password_login"`
	AllowAdminPasswordLogin                    types.Bool   `tfsdk:"allow_admin_password_login"`
	AllowPasswordLoginOnLan                    types.Bool   `tfsdk:"allow_password_login_on_lan"`
	PasswordLoginExemptCidrs                   types.List   `tfsdk:"password_login_exempt_cidrs"`
	EnablePasswordRecovery                     types.Bool   `tfsdk:"enable_password_recovery"`
	HideBuiltinForgotPassword                  types.Bool   `tfsdk:"hide_builtin_forgot_password"`
	LoginLinksBelowQuickConnect                types.Bool   `tfsdk:"login_links_below_quick_connect"`
	AuditLogMaxEntries                         types.Int64  `tfsdk:"audit_log_max_entries"`
	NtfyURL                                    types.String `tfsdk:"ntfy_url"`
	NtfyTopic                                  types.String `tfsdk:"ntfy_topic"`
	NtfyToken                                  types.String `tfsdk:"ntfy_token"`
	NtfyUsername                               types.String `tfsdk:"ntfy_username"`
	NtfyPassword                               types.String `tfsdk:"ntfy_password"`
	GotifyURL                                  types.String `tfsdk:"gotify_url"`
	GotifyAppToken                             types.String `tfsdk:"gotify_app_token"`
	AllowPrivateNotificationTargets            types.Bool   `tfsdk:"allow_private_notification_targets"`
	NotifyEmailAddresses                       types.List   `tfsdk:"notify_email_addresses"`
	SMTPHost                                   types.String `tfsdk:"smtp_host"`
	SMTPPort                                   types.Int64  `tfsdk:"smtp_port"`
	SMTPUseSsl                                 types.Bool   `tfsdk:"smtp_use_ssl"`
	SMTPUsername                               types.String `tfsdk:"smtp_username"`
	SMTPPassword                               types.String `tfsdk:"smtp_password"`
	SMTPFromAddress                            types.String `tfsdk:"smtp_from_address"`
	SMTPFromName                               types.String `tfsdk:"smtp_from_name"`
	UserEmails                                 types.List   `tfsdk:"user_emails"`
	TotpIssuerName                             types.String `tfsdk:"totp_issuer_name"`
	DefaultLanguage                            types.String `tfsdk:"default_language"`
	PreVerifyWindowSeconds                     types.Int64  `tfsdk:"pre_verify_window_seconds"`
	TrustCookieTTLDays                         types.Int64  `tfsdk:"trust_cookie_ttl_days"`
	NatHairpinSelfIPBypass                     types.Bool   `tfsdk:"nat_hairpin_self_ip_bypass"`
	DefaultMaxConcurrentSessions               types.Int64  `tfsdk:"default_max_concurrent_sessions"`
	EnrollmentDeadline                         types.String `tfsdk:"enrollment_deadline"`
	WebhookURL                                 types.String `tfsdk:"webhook_url"`
	WebhookSecret                              types.String `tfsdk:"webhook_secret"`
	WebhookHeaders                             types.List   `tfsdk:"webhook_headers"`
	GeoIPAsnDbPath                             types.String `tfsdk:"geo_ip_asn_db_path"`
	GeoIPCountryDbPath                         types.String `tfsdk:"geo_ip_country_db_path"`
	WebauthnRpID                               types.String `tfsdk:"webauthn_rp_id"`
	WebauthnOrigins                            types.List   `tfsdk:"webauthn_origins"`
	PublicBaseURL                              types.String `tfsdk:"public_base_url"`
	BypassForExternalAuthProviders             types.Bool   `tfsdk:"bypass_for_external_auth_providers"`
	OidcProviders                              types.List   `tfsdk:"oidc_providers"`
	GeoIPCityDbPath                            types.String `tfsdk:"geo_ip_city_db_path"`
	IPBanEnabled                               types.Bool   `tfsdk:"ip_ban_enabled"`
	IPBanFailureThreshold                      types.Int64  `tfsdk:"ip_ban_failure_threshold"`
	IPBanFailureWindowMinutes                  types.Int64  `tfsdk:"ip_ban_failure_window_minutes"`
	IPBanDurationHours                         types.Int64  `tfsdk:"ip_ban_duration_hours"`
	IPBanExemptCidrs                           types.List   `tfsdk:"ip_ban_exempt_cidrs"`
	ImpossibleTravelEnabled                    types.Bool   `tfsdk:"impossible_travel_enabled"`
	ImpossibleTravelMaxKmh                     types.Int64  `tfsdk:"impossible_travel_max_kmh"`
	WebhookEd25519PrivateKey                   types.String `tfsdk:"webhook_ed25519_private_key"`
	OnboardingPasswordMinLength                types.Int64  `tfsdk:"onboarding_password_min_length"`
	OnboardingPasswordRequireUppercase         types.Bool   `tfsdk:"onboarding_password_require_uppercase"`
	OnboardingPasswordRequireLowercase         types.Bool   `tfsdk:"onboarding_password_require_lowercase"`
	OnboardingPasswordRequireDigit             types.Bool   `tfsdk:"onboarding_password_require_digit"`
	OnboardingPasswordRequireSymbol            types.Bool   `tfsdk:"onboarding_password_require_symbol"`
	AllowAppPasswordsWhenPasswordLoginDisabled types.Bool   `tfsdk:"allow_app_passwords_when_password_login_disabled"`
	GeoProtectionHandledExternally             types.Bool   `tfsdk:"geo_protection_handled_externally"`
	HideTwoFactorSetupForSSOUsers              types.Bool   `tfsdk:"hide_two_factor_setup_for_sso_users"`
	SuspiciousLoginEnabled                     types.Bool   `tfsdk:"suspicious_login_enabled"`
	TelegramBotToken                           types.String `tfsdk:"telegram_bot_token"`
	TelegramChatID                             types.String `tfsdk:"telegram_chat_id"`
	WelcomeEmailEnabled                        types.Bool   `tfsdk:"welcome_email_enabled"`
	AppPasswordRefusedClients                  types.List   `tfsdk:"app_password_refused_clients"`
	AcceptCodeAfterPassword                    types.Bool   `tfsdk:"accept_code_after_password"`
	AcceptSignInCodeAlone                      types.Bool   `tfsdk:"accept_sign_in_code_alone"`
	SendSignInCodeToApps                       types.Bool   `tfsdk:"send_sign_in_code_to_apps"`
	HeaderSignInEnabled                        types.Bool   `tfsdk:"header_sign_in_enabled"`
	HeaderSignInUserHeader                     types.String `tfsdk:"header_sign_in_user_header"`
	HeaderSignInGroupsHeader                   types.String `tfsdk:"header_sign_in_groups_header"`
	HeaderSignInAllowedGroups                  types.List   `tfsdk:"header_sign_in_allowed_groups"`
	HeaderSignInProxyCidrs                     types.List   `tfsdk:"header_sign_in_proxy_cidrs"`
	HeaderSignInEmailDomains                   types.List   `tfsdk:"header_sign_in_email_domains"`
	HeaderSignInBypassPluginTwoFa              types.Bool   `tfsdk:"header_sign_in_bypass_plugin_two_fa"`
	HeaderSignInAllowAdmins                    types.Bool   `tfsdk:"header_sign_in_allow_admins"`
	ApplyBrandingCSS                           types.Bool   `tfsdk:"apply_branding_css"`
	GeoIPAutoUpdate                            types.Bool   `tfsdk:"geo_ip_auto_update"`
	PasskeysEnabled                            types.Bool   `tfsdk:"passkeys_enabled"`
	SMTPPasswordWO                             types.String `tfsdk:"smtp_password_wo"`
	SMTPPasswordWOVersion                      types.Int64  `tfsdk:"smtp_password_wo_version"`
	NtfyTokenWO                                types.String `tfsdk:"ntfy_token_wo"`
	NtfyTokenWOVersion                         types.Int64  `tfsdk:"ntfy_token_wo_version"`
	NtfyPasswordWO                             types.String `tfsdk:"ntfy_password_wo"`
	NtfyPasswordWOVersion                      types.Int64  `tfsdk:"ntfy_password_wo_version"`
	GotifyAppTokenWO                           types.String `tfsdk:"gotify_app_token_wo"`
	GotifyAppTokenWOVersion                    types.Int64  `tfsdk:"gotify_app_token_wo_version"`
	TelegramBotTokenWO                         types.String `tfsdk:"telegram_bot_token_wo"`
	TelegramBotTokenWOVersion                  types.Int64  `tfsdk:"telegram_bot_token_wo_version"`
	WebhookSecretWO                            types.String `tfsdk:"webhook_secret_wo"`
	WebhookSecretWOVersion                     types.Int64  `tfsdk:"webhook_secret_wo_version"`
	WebhookEd25519PrivateKeyWO                 types.String `tfsdk:"webhook_ed25519_private_key_wo"`
	WebhookEd25519PrivateKeyWOVersion          types.Int64  `tfsdk:"webhook_ed25519_private_key_wo_version"`
	WebhookHeadersWO                           types.Map    `tfsdk:"webhook_headers_wo"`
	WebhookHeadersWOVersion                    types.Int64  `tfsdk:"webhook_headers_wo_version"`
	OidcClientSecretsWO                        types.Map    `tfsdk:"oidc_client_secrets_wo"`
	OidcClientSecretsWOVersion                 types.Int64  `tfsdk:"oidc_client_secrets_wo_version"`
}

var securityPluginWire = sync.OnceValues(func() (*wire.Binding, error) {
	opts := []wire.Option{
		wire.Identity("id", "plugin_id"),
		wire.Key("hide_builtin_forgot_password", "HideBuiltInForgotPassword"),
		wire.Key("hide_builtin_passkey_button", "HideBuiltInPasskeyButton"),
		wire.Key("hide_builtin_two_factor_button", "HideBuiltInTwoFactorButton"),
		wire.Key("webauthn_origins", "WebAuthnOrigins"),
		wire.Key("webauthn_rp_id", "WebAuthnRpId"),
		wire.CarryServed("oidc_providers", "CreatedAt", "id"),
		wire.WithCodec("enrollment_deadline", sameInstantCodec{}),
		wire.ReadMissingAs("enrollment_deadline", types.StringValue("")),
	}
	opts = append(opts, securityPluginSecretOptions()...)
	for attrPath, sep := range securityPluginDelimited {
		opts = append(opts, wire.Delimited(attrPath, sep))
	}
	omittedWhenFalse := []string{
		"allow_indefinite_trust", "onboarding_password_require_uppercase",
		"onboarding_password_require_lowercase", "onboarding_password_require_digit",
		"onboarding_password_require_symbol",
	}
	for _, name := range omittedWhenFalse {
		opts = append(opts, wire.ReadMissingAs(name, types.BoolValue(false)))
	}
	return wire.Bind(schemaOf(&JellyfinSecurityPluginConfigurationResource{}), "JellyfinSecurity", opts...)
})

// securityPluginDelimited maps each list attribute that the plugin stores as
// one string to the separator it joins the values with.
var securityPluginDelimited = map[string]string{
	"header_sign_in_allowed_groups":                    ",",
	"header_sign_in_email_domains":                     ",",
	"oidc_providers.scopes":                            " ",
	"oidc_providers.acr_values":                        " ",
	"oidc_providers.allowed_groups":                    ",",
	"oidc_providers.admin_groups":                      ",",
	"oidc_providers.additional_allowed_cidrs":          ",",
	"oidc_providers.role_library_mappings.library_ids": ",",
}

// delimitedValues rejects values that would read back as other values once
// joined with sep: one holding sep splits in two, and an empty one vanishes.
func delimitedValues(a schema.ListAttribute, attrPath string) schema.ListAttribute {
	sep := securityPluginDelimited[attrPath]
	name := map[string]string{" ": "a space", ",": "a comma"}[sep]
	a.Validators = append(a.Validators, listvalidator.ValueStringsAre(
		stringvalidator.LengthAtLeast(1),
		stringvalidator.RegexMatches(regexp.MustCompile("^[^"+regexp.QuoteMeta(sep)+"]*$"),
			"must not contain "+name+", which separates the values the plugin stores"),
	))
	return a
}

func (r *JellyfinSecurityPluginConfigurationResource) Wire() (*wire.Binding, error) {
	return securityPluginWire()
}

// NewJellyfinSecurityPluginConfigurationResource creates a new JellyfinSecurity plugin configuration resource.
func NewJellyfinSecurityPluginConfigurationResource() resource.Resource {
	return &JellyfinSecurityPluginConfigurationResource{}
}

func (r *JellyfinSecurityPluginConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_security_plugin_configuration"
}

func (r *JellyfinSecurityPluginConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	sensitiveString := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			Description:         desc,
			MarkdownDescription: desc,
			Optional:            true,
			Computed:            true,
			Sensitive:           true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		}
	}
	sensitiveStringList := func(desc string) schema.ListAttribute {
		a := optionalStringList(desc)
		a.Sensitive = true
		return a
	}

	// No UseStateForUnknown on element attributes: it pairs by index, so a
	// reorder would plan another element's values, secrets included.
	elementSensitiveString := func(desc string) schema.StringAttribute {
		a := sensitiveString(desc)
		a.PlanModifiers = nil
		return a
	}

	enrollmentDeadline := optionalString("2FA enrollment deadline as an ISO 8601 date-time, e.g. `2030-01-01T00:00:00Z`, or an empty string for none, which clears a deadline set before.")
	enrollmentDeadline.Validators = []validator.String{
		stringvalidator.RegexMatches(isoDateTimePattern, "must be an ISO 8601 date-time such as 2030-01-01T00:00:00Z, or empty"),
	}
	enrollmentDeadline.PlanModifiers = []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown(), sameInstantPlanModifier{}}

	resp.Schema = schema.Schema{
		Description:         "Manages the JellyfinSecurity plugin configuration with typed attributes.",
		MarkdownDescription: "Manages the JellyfinSecurity plugin configuration with typed attributes.",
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
			"enabled":                            optionalBool("Whether the plugin is enabled."),
			"block_empty_password_login":         optionalBool("Block login for users with empty passwords."),
			"require_challenge_ip_match":         optionalBool("Require challenge token IP to match request IP."),
			"registered_device_max_age_days":     optionalInt("Max age in days for registered devices."),
			"bare_device_id_bypass_enabled":      optionalBool("Enable bypass for bare device IDs."),
			"require_two_factor_to_disable":      optionalBool("Require 2FA to disable the plugin."),
			"self_service_step_up_mode":          optionalString("Self-service step-up mode: Off, UserChoice, or Forced."),
			"step_up_level":                      optionalString("Step-up level: Off, Destructive, AllConfigChanges, or Everything."),
			"step_up_window_seconds":             optionalInt("Step-up authentication window in seconds."),
			"allow_indefinite_trust":             optionalBool("Allow indefinite trust for devices."),
			"hide_builtin_two_factor_button":     optionalBool("Hide the built-in 2FA login button."),
			"hide_builtin_passkey_button":        optionalBool("Hide the built-in passkey login button."),
			"enforcement_scope":                  optionalString("2FA enforcement scope: Optional, Admins, or All."),
			"lan_bypass_enabled":                 optionalBool("Enable LAN bypass for 2FA."),
			"lan_bypass_cidrs":                   optionalStringList("CIDR ranges that bypass 2FA on LAN."),
			"trust_forwarded_for":                optionalBool("Trust X-Forwarded-For header."),
			"trusted_proxy_cidrs":                optionalStringList("Trusted proxy CIDR ranges."),
			"email_otp_enabled":                  optionalBool("Enable email OTP."),
			"hibp_enabled":                       optionalBool("Enable Have I Been Pwned password check."),
			"email_otp_ttl_seconds":              optionalInt("Email OTP time-to-live in seconds."),
			"challenge_token_ttl_seconds":        optionalInt("Challenge token time-to-live in seconds."),
			"pairing_code_ttl_seconds":           optionalInt("Pairing code time-to-live in seconds."),
			"max_failed_attempts":                optionalInt("Max failed auth attempts before lockout."),
			"lockout_duration_minutes":           optionalInt("Lockout duration in minutes."),
			"exempt_administrators_from_lockout": optionalBool("Exempt administrators from lockout."),
			"disable_password_login":             optionalBool("Disable password login entirely."),
			"allow_admin_password_login":         optionalBool("Allow password login for administrators."),
			"allow_password_login_on_lan":        optionalBool("Allow password login on LAN."),
			"password_login_exempt_cidrs":        optionalStringList("CIDR ranges exempt from password login disable."),
			"enable_password_recovery":           optionalBool("Enable password recovery."),
			"hide_builtin_forgot_password":       optionalBool("Hide the built-in forgot password link."),
			"login_links_below_quick_connect":    optionalBool("Show login links below Quick Connect."),
			"audit_log_max_entries":              optionalInt("Max audit log entries."),
			"ntfy_url":                           optionalString("ntfy notification URL."),
			"ntfy_topic":                         optionalString("ntfy notification topic."),
			"ntfy_token":                         sensitiveString("ntfy access token; takes precedence over ntfy_username/ntfy_password."),
			"ntfy_username":                      optionalString("ntfy username for HTTP Basic auth; used only when ntfy_token is empty."),
			"ntfy_password":                      sensitiveString("ntfy password for HTTP Basic auth."),
			"gotify_url":                         optionalString("Gotify notification URL."),
			"gotify_app_token":                   sensitiveString("Gotify app token."),
			"allow_private_notification_targets": optionalBool("Allow private network notification targets."),
			"notify_email_addresses":             optionalStringList("Email addresses to notify."),
			"smtp_host":                          optionalString("SMTP server host."),
			"smtp_port":                          optionalInt("SMTP server port."),
			"smtp_use_ssl":                       optionalBool("Use SSL for SMTP."),
			"smtp_username":                      optionalString("SMTP username."),
			"smtp_password":                      sensitiveString("SMTP password."),
			"smtp_from_address":                  optionalString("SMTP from address."),
			"smtp_from_name":                     optionalString("SMTP from name."),
			"user_emails": schema.ListNestedAttribute{
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"user_id": elementString("Jellyfin user ID."),
						"email":   elementString("User email address."),
					},
				},
				Description:         "User email mappings.",
				MarkdownDescription: "User email mappings.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
					useStateForUnknownByKey([]string{"user_id"}),
				},
			},
			"totp_issuer_name":                   optionalString("TOTP issuer name."),
			"default_language":                   optionalString("Default language code."),
			"pre_verify_window_seconds":          optionalInt("Pre-verify window in seconds."),
			"trust_cookie_ttl_days":              optionalInt("Trust cookie TTL in days."),
			"nat_hairpin_self_ip_bypass":         optionalBool("Enable NAT hairpin self-IP bypass."),
			"default_max_concurrent_sessions":    optionalInt("Default max concurrent sessions per user (0 = unlimited)."),
			"enrollment_deadline":                enrollmentDeadline,
			"webhook_url":                        sensitiveString("Webhook notification URL. Sensitive, as receivers such as Discord and Slack take a token in the URL."),
			"webhook_secret":                     sensitiveString("Webhook signing secret."),
			"webhook_headers":                    sensitiveStringList("Extra webhook headers, one \"Name: Value\" entry each. Sensitive, as receivers authenticate with a header such as Authorization."),
			"geo_ip_asn_db_path":                 optionalString("Path to GeoIP ASN database."),
			"geo_ip_country_db_path":             optionalString("Path to GeoIP country database."),
			"webauthn_rp_id":                     optionalString("WebAuthn relying party ID."),
			"webauthn_origins":                   optionalStringList("WebAuthn allowed origins."),
			"bypass_for_external_auth_providers": optionalBool("Bypass 2FA for external auth providers."),
			"oidc_providers": schema.ListNestedAttribute{
				NestedObject: schema.NestedAttributeObject{
					Attributes: oidcProviderAttributes(elementBool, elementString, elementSensitiveString, elementStringList),
				},
				Description:         "List of OIDC provider configurations.",
				MarkdownDescription: "List of OIDC provider configurations.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
					useStateForUnknownByKey([]string{"id"}),
				},
			},
			"geo_ip_city_db_path":                              optionalString("Path to GeoIP city database."),
			"ip_ban_enabled":                                   optionalBool("Enable IP banning."),
			"ip_ban_failure_threshold":                         optionalInt("IP ban failure threshold."),
			"ip_ban_failure_window_minutes":                    optionalInt("IP ban failure window in minutes."),
			"ip_ban_duration_hours":                            optionalInt("IP ban duration in hours."),
			"ip_ban_exempt_cidrs":                              optionalStringList("CIDR ranges exempt from IP banning."),
			"impossible_travel_enabled":                        optionalBool("Enable impossible travel detection."),
			"impossible_travel_max_kmh":                        optionalInt("Impossible travel max speed in km/h."),
			"webhook_ed25519_private_key":                      sensitiveString("Webhook Ed25519 private key."),
			"onboarding_password_min_length":                   optionalInt("Onboarding password minimum length."),
			"onboarding_password_require_uppercase":            optionalBool("Require uppercase in onboarding passwords."),
			"onboarding_password_require_lowercase":            optionalBool("Require lowercase in onboarding passwords."),
			"onboarding_password_require_digit":                optionalBool("Require digit in onboarding passwords."),
			"onboarding_password_require_symbol":               optionalBool("Require symbol in onboarding passwords."),
			"pair_device_on_second_screen_approval":            optionalBool("Remember a device signed in through a second-screen approval (OIDC device flow or Quick Connect) in the user's paired devices. Requires plugin 2.6.3 or later."),
			"public_base_url":                                  optionalString("Public base URL of the server, used for OIDC redirect URIs, pairing QR codes and password reset links. Empty uses the request host. Requires plugin 2.6.3 or later."),
			"allow_app_passwords_when_password_login_disabled": optionalBool("While disable_password_login is on, still let users sign in with one of their app passwords, never the account password, for native apps that ask for a password. An app password keeps working after the identity provider stops letting its user in, until it is revoked. Requires plugin 2.6.4 or later."),
			"geo_protection_handled_externally":                optionalBool("Geographic checks are done outside the plugin (a WAF, CrowdSec, a firewall): the security score leaves impossible-travel detection out while it is off or has no city database, instead of counting it as failed. Turns no detector on or off. Requires plugin 2.6.4 or later."),
			"hide_two_factor_setup_for_sso_users":              optionalBool("Hide the plugin's own two-factor setup on the account page from non-administrators with a linked identity provider. A factor the user already has stays visible so it can be removed. A UI gate only. Requires plugin 2.6.4 or later."),
			"suspicious_login_enabled":                         optionalBool("Run the suspicious-login detector when an ASN or country database is configured. Off keeps the database paths and does not stop impossible-travel alerts. The plugin defaults to on. Requires plugin 2.6.4 or later."),
			"telegram_bot_token":                               sensitiveString("Telegram bot token from @BotFather. With telegram_chat_id also set, security alerts go to that chat. Requires plugin 2.6.4 or later."),
			"telegram_chat_id":                                 optionalString("Telegram chat that receives security alerts: a user or group ID (group and channel IDs are negative) or a public channel's @username. Requires plugin 2.6.4 or later."),
			"welcome_email_enabled":                            optionalBool("Send a one-off welcome email the first time a user registers or changes their MFA email address, which also catches a mistyped address. Does nothing unless SMTP is configured. The plugin defaults to on. Requires plugin 2.6.5 or later."),
			"app_password_refused_clients":                     optionalStringList("Client names, matched case-insensitively, that may not sign in with an app password, on top of the always-refused Jellyfin Web. Do not list clients that cannot show the 2FA challenge, or their users lose their only way in. Requires plugin 2.6.5 or later."),
			"accept_code_after_password":                       optionalBool("Accept the current authenticator code typed right after the password, with no space (\"MyPassword123456\"), when an app signs in with a password, for apps that cannot show the 2FA challenge. The code then travels with the password through the app. Requires plugin 2.7.0 or later."),
			"send_sign_in_code_to_apps":                        optionalBool("When an app that cannot show the 2FA challenge signs in with the right password, also send an 8-digit sign-in code to the account's email address and linked Telegram chat; the user signs in again with the password followed by the code. Needs email_otp_enabled. Requires plugin 2.7.0 or later."),
			"accept_sign_in_code_alone":                        optionalBool("With send_sign_in_code_to_apps on, accept the sign-in code alone in place of the password on the second attempt, once, and only from the same account, device, app, password and client address. The security score counts it as an open escape hatch. Requires plugin 2.7.0 or later."),
			"header_sign_in_enabled":                           optionalBool("Sign in the user that a trusted reverse proxy names in header_sign_in_user_header. The proxy is trusted by its own TCP address, matched against header_sign_in_proxy_cidrs only, never against trusted_proxy_cidrs or X-Forwarded-For. Requires plugin 2.7.0 or later."),
			"header_sign_in_user_header":                       optionalString("Header that carries the user, e.g. `X-NetBird-User` or `Remote-User`. Empty keeps header sign-in inert. Requires plugin 2.7.0 or later."),
			"header_sign_in_groups_header":                     optionalString("Header with comma-separated group names, e.g. `X-NetBird-Groups`; read only for header_sign_in_allowed_groups. Requires plugin 2.7.0 or later."),
			"header_sign_in_allowed_groups":                    delimitedValues(optionalStringList("Groups, matched case-insensitively, of which a user signing in through the header must be in at least one; empty allows any. Groups grant nothing else. Requires plugin 2.7.0 or later."), "header_sign_in_allowed_groups"),
			"header_sign_in_proxy_cidrs":                       optionalStringList("Addresses of the reverse proxy itself. An empty list, or an entry broader than /8 (IPv4) or /16 (IPv6), trusts nothing. Requires plugin 2.7.0 or later."),
			"header_sign_in_email_domains":                     delimitedValues(optionalStringList("Email domains: when the header holds an email address in one of them, the part before the @ is also tried as the Jellyfin username. Empty tries only the header value itself. Requires plugin 2.7.0 or later."), "header_sign_in_email_domains"),
			"header_sign_in_bypass_plugin_two_fa":              optionalBool("Skip the plugin's 2FA for header sign-ins, as the proxy already authenticated the user. The plugin defaults to on. Requires plugin 2.7.0 or later."),
			"header_sign_in_allow_admins":                      optionalBool("Let administrator accounts sign in through the header. Off, a misconfigured proxy cannot hand out administration. Requires plugin 2.7.0 or later."),
			"apply_branding_css":                               optionalBool("Also give the plugin's standalone pages (sign-in, challenge, setup, pairing confirmation, password reset and set password) the server's custom CSS from the Branding dashboard. CSS written for Jellyfin's own pages can then style elements such as body, input or button on these pages too. Requires plugin 2.8.0 or later."),
			"geo_ip_auto_update":                               optionalBool("Download DB-IP's free Lite GeoIP databases into the plugin's data folder instead of reading geo_ip_asn_db_path, geo_ip_country_db_path and geo_ip_city_db_path, which are kept but not read while this is on. The download runs at startup, every 24 hours and right after this is turned on. Requires plugin 2.8.0 or later."),
			"passkeys_enabled":                                 optionalBool("Whether passkeys can be used on this server. Off, the server refuses passkey registration and sign-in and a stored passkey no longer counts as a factor; stored passkeys are kept for when it is turned back on. The plugin refuses to turn it off, failing the apply, while a user would be left with no other way to answer the sign-in challenge. Unlike hide_builtin_passkey_button, the server enforces it. The plugin defaults to on. Requires plugin 2.8.0 or later."),
		},
	}
	addSecurityPluginWriteOnly(resp.Schema.Attributes)
}

func oidcProviderAttributes(
	optionalBool func(string) schema.BoolAttribute,
	optionalString func(string) schema.StringAttribute,
	sensitiveString func(string) schema.StringAttribute,
	optionalStringList func(string) schema.ListAttribute,
) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":                          optionalString("Provider ID (callback URL slug)."),
		"display_name":                optionalString("Display name for the provider."),
		"preset":                      optionalString("Provider preset (e.g. generic, authentik)."),
		"discovery_url":               optionalString("OIDC discovery URL."),
		"client_id":                   optionalString("OIDC client ID."),
		"client_secret":               sensitiveString("OIDC client secret."),
		"scopes":                      delimitedValues(optionalStringList("OIDC scopes (space-delimited on wire)."), "oidc_providers.scopes"),
		"acr_values":                  delimitedValues(optionalStringList("OIDC ACR values (space-delimited on wire)."), "oidc_providers.acr_values"),
		"username_claim":              optionalString("JWT claim for username."),
		"allowed_groups":              delimitedValues(optionalStringList("Groups allowed to log in (comma-delimited on wire)."), "oidc_providers.allowed_groups"),
		"admin_groups":                delimitedValues(optionalStringList("Groups granted admin (comma-delimited on wire)."), "oidc_providers.admin_groups"),
		"allow_admin_group_elevation": optionalBool("Allow admin group elevation."),
		"template_user_id":            optionalString("Template user ID for auto-created users."),
		"auto_create_users":           optionalBool("Auto-create users on first login."),
		"require_idp_mfa":             optionalBool("Require IdP MFA."),
		"bypass_plugin_two_fa":        optionalBool("Bypass plugin 2FA for this provider."),
		"enabled":                     optionalBool("Whether this provider is enabled."),
		"show_login_button":           optionalBool("Show login button for this provider."),
		"force_https":                 optionalBool("Force HTTPS for redirect URI."),
		"allow_private_networks":      optionalBool("Allow private network redirect URIs."),
		"additional_allowed_cidrs":    delimitedValues(optionalStringList("Additional allowed CIDRs (comma-delimited on wire)."), "oidc_providers.additional_allowed_cidrs"),
		"sync_profile_picture":        optionalBool("Sync profile picture from IdP."),
		"picture_claim":               optionalString("JWT claim for profile picture."),
		"prompt_select_account":       optionalBool("Prompt for account selection."),
		"omit_prompt_login":           optionalBool("Omit prompt=login from auth request."),
		"apply_role_library_access":   optionalBool("Apply role-based library access."),
		"role_library_mappings": schema.ListNestedAttribute{
			NestedObject: schema.NestedAttributeObject{
				Attributes: map[string]schema.Attribute{
					"role":        optionalString("Role name."),
					"library_ids": delimitedValues(optionalStringList("Library IDs (comma-delimited on wire)."), "oidc_providers.role_library_mappings.library_ids"),
				},
			},
			Description:         "Role-to-library access mappings.",
			MarkdownDescription: "Role-to-library access mappings.",
			Optional:            true,
			Computed:            true,
		},
		"email_claim":                      optionalString("JWT claim for email."),
		"sync_email_from_claim":            optionalBool("Sync email from claim."),
		"button_text":                      optionalString("Login button text."),
		"button_icon_url":                  optionalString("Login button icon URL."),
		"force_password_setup":             optionalBool("Force password setup on first login."),
		"link_existing_users_by_username":  optionalBool("Link an unlinked identity to an existing non-administrator user with the same username."),
		"rp_initiated_logout_enabled":      optionalBool("End the provider session on Jellyfin sign-out (OIDC RP-Initiated Logout)."),
		"rp_initiated_logout_redirect_uri": optionalString("Absolute https post_logout_redirect_uri; must be registered at the IdP."),
		"auto_redirect":                    optionalBool("Send Jellyfin's login page in a web browser straight to this provider's sign-in, without a click. Needs show_login_button; the Jellyfin apps keep the button, and opening the login page with `?oidcAuto=0` skips the redirect. If several providers set it, the first in the list wins. Requires plugin 2.7.0 or later."),
		"created_at": schema.StringAttribute{
			Description:         "Creation timestamp (server-managed).",
			MarkdownDescription: "Creation timestamp (server-managed).",
			Computed:            true,
		},
	}
}

func (r *JellyfinSecurityPluginConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configuredClient(req.ProviderData, "Resource", &resp.Diagnostics)
}

func (r *JellyfinSecurityPluginConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Config, req.Plan, nil, &resp.State, &resp.Diagnostics)
}

func (r *JellyfinSecurityPluginConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	r.read(ctx, req.State, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	if p, found, err := r.securityPlugin(ctx); err == nil && found {
		warnIfNewerThanSupported(p.Version, &resp.Diagnostics)
	}
}

func (r *JellyfinSecurityPluginConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Config, req.Plan, &req.State, &resp.State, &resp.Diagnostics)
}

func (r *JellyfinSecurityPluginConfigurationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// Plugin configuration cannot truly be deleted.
}

func (r *JellyfinSecurityPluginConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("plugin_id"), req, resp)
}

// securityPlugin returns the entry of the JellyfinSecurity plugin that
// jellyfin_plugin reads, the newest GET /Plugins lists other than one Jellyfin
// deletes at the next restart, and whether there is one.
func (r *JellyfinSecurityPluginConfigurationResource) securityPlugin(ctx context.Context) (client.InstalledPlugin, bool, error) {
	plugins, err := r.client.GetInstalledPlugins(ctx)
	if err != nil {
		return client.InstalledPlugin{}, false, err
	}
	p, found := selectInstalledPlugin(plugins, jellyfinSecurityPluginID, "", "")
	return p, found, nil
}

// requireInstalled reports, unless Jellyfin has the JellyfinSecurity plugin
// installed and can load it, why its configuration cannot be written, and
// otherwise returns its version: that of the entry securityPlugin selects, or,
// when Jellyfin does not load that one, of another entry it lists as Active,
// whose build it has loaded.
func (r *JellyfinSecurityPluginConfigurationResource) requireInstalled(ctx context.Context, diags *diag.Diagnostics) (version string, ok bool) {
	plugins, err := r.client.GetInstalledPlugins(ctx)
	if err != nil {
		diags.AddError("Failed to check installed plugins", err.Error())
		return "", false
	}
	p, found := selectInstalledPlugin(plugins, jellyfinSecurityPluginID, "", "")
	if found && (p.Status == pluginStatusDisabled || p.Status == pluginStatusNotSupported || p.Status == pluginStatusMalfunctioned) {
		for _, listed := range plugins {
			if listed.Status == pluginStatusActive && normalizeGUID(listed.ID) == normalizeGUID(jellyfinSecurityPluginID) {
				p = listed
				break
			}
		}
	}
	switch {
	case !found:
		diags.AddError(
			"JellyfinSecurity plugin not installed",
			fmt.Sprintf("JellyfinSecurity plugin %s is not installed on the server. Register the plugin repository and install the plugin before managing its configuration, for example with the jellyfin_plugin_repository and jellyfin_plugin resources.", jellyfinSecurityPluginID),
		)
	case p.Status == pluginStatusDisabled:
		diags.AddError("JellyfinSecurity plugin not loaded", fmt.Sprintf(
			"Jellyfin lists JellyfinSecurity plugin %s at %s with the status Disabled, so it does not load the plugin or apply its configuration. "+
				"Enable the plugin on the Plugins page of the Jellyfin dashboard and restart the server before managing its configuration.", jellyfinSecurityPluginID, p.Version))
	case p.Status == pluginStatusNotSupported:
		diags.AddError("JellyfinSecurity plugin not loaded", fmt.Sprintf(
			"Jellyfin lists JellyfinSecurity plugin %s at %s with the status NotSupported: it targets another Jellyfin version than this server runs, so Jellyfin does not load it. "+
				"Install a build for this server, for example with a jellyfin_plugin whose version is supported, and restart the server.", jellyfinSecurityPluginID, p.Version))
	case p.Status == pluginStatusMalfunctioned:
		diags.AddError("JellyfinSecurity plugin not loaded", fmt.Sprintf(
			"Jellyfin lists JellyfinSecurity plugin %s at %s with the status Malfunctioned: Jellyfin failed to load it, and the server log names the error. "+
				"Reinstall the plugin or install another version, and restart the server.", jellyfinSecurityPluginID, p.Version))
	default:
		return p.Version, true
	}
	return "", false
}

func warnIfNewerThanSupported(version string, diags *diag.Diagnostics) {
	if detail, ok := versionNewerWarning("JellyfinSecurity plugin", pluginRelease(version), pluginRelease(supportedSecurityPluginVersion())); ok {
		diags.AddWarning("JellyfinSecurity plugin version newer than supported", detail)
	}
}

// apply writes plan, sending the write-only values in config that differ from
// prior, the state before an update, which is nil on create.
func (r *JellyfinSecurityPluginConfigurationResource) apply(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, prior, state *tfsdk.State, diags *diag.Diagnostics) {
	var data JellyfinSecurityPluginConfigurationResourceModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	version, ok := r.requireInstalled(ctx, diags)
	if !ok {
		return
	}
	requireMaskingPlugin(ctx, config, version, diags)
	doc := r.document(data.PluginID.ValueString())
	doc.patch = securityPluginPatch(ctx, config, prior, diags)
	if diags.HasError() {
		return
	}
	b := wireBinding(diags, securityPluginWire)
	if b == nil || !doc.write(ctx, b, &data, diags) {
		return
	}
	data.ID = data.PluginID
	diags.Append(state.Set(ctx, &data)...)
	if diags.HasError() {
		return
	}
	warnIfNewerThanSupported(version, diags)
}

func (r *JellyfinSecurityPluginConfigurationResource) document(pluginID string) document {
	return document{
		what: "JellyfinSecurity plugin configuration",
		get: func(ctx context.Context) (string, error) {
			return r.client.GetPluginConfiguration(ctx, pluginID)
		},
		put: func(ctx context.Context, raw string) error {
			return r.client.UpdatePluginConfiguration(ctx, pluginID, raw)
		},
	}
}

func (r *JellyfinSecurityPluginConfigurationResource) read(ctx context.Context, prior tfsdk.State, state *tfsdk.State, diags *diag.Diagnostics) {
	var data JellyfinSecurityPluginConfigurationResourceModel
	diags.Append(prior.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}
	b := wireBinding(diags, securityPluginWire)
	if b == nil {
		return
	}
	doc := r.document(data.PluginID.ValueString())
	doc.gone = state.RemoveResource
	if !doc.read(ctx, b, &data, diags) {
		return
	}
	data.ID = data.PluginID
	diags.Append(state.Set(ctx, &data)...)
}

// keepSameInstant returns prior when served names the same instant, so a
// configured date-time survives .NET's round-trip rewrite.
func keepSameInstant(prior, served types.String) types.String {
	if sameInstant(prior, served) {
		return prior
	}
	return served
}

func sameInstant(a, b types.String) bool {
	if a.IsNull() || a.IsUnknown() || b.IsNull() || b.IsUnknown() {
		return false
	}
	at, ok := parseISODateTime(a.ValueString())
	if !ok {
		return false
	}
	bt, ok := parseISODateTime(b.ValueString())
	return ok && at.Equal(bt)
}

// sameInstantCodec reads a date-time back as its prior value when both name
// the same instant; see keepSameInstant.
type sameInstantCodec struct{}

func (sameInstantCodec) String() string { return "same-instant" }

func (sameInstantCodec) Encode(_ context.Context, v attr.Value) (json.RawMessage, diag.Diagnostics) {
	s, _ := v.(basetypes.StringValue)
	b, err := json.Marshal(s.ValueString())
	if err != nil {
		return nil, diag.Diagnostics{diag.NewErrorDiagnostic("Failed to encode a date-time", err.Error())}
	}
	return b, nil
}

func (sameInstantCodec) Decode(_ context.Context, raw json.RawMessage, prior attr.Value, _ attr.Type) (attr.Value, diag.Diagnostics) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return types.StringNull(), nil
	}
	p, _ := prior.(basetypes.StringValue)
	return keepSameInstant(p, types.StringValue(s)), nil
}

// sameInstantPlanModifier plans the prior value when the configuration names
// the same instant.
type sameInstantPlanModifier struct{}

func (sameInstantPlanModifier) Description(context.Context) string {
	return "Keeps the prior value when the configured date-time names the same instant."
}

func (m sameInstantPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (sameInstantPlanModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if sameInstant(req.ConfigValue, req.StateValue) {
		resp.PlanValue = req.StateValue
	}
}

func parseISODateTime(v string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
