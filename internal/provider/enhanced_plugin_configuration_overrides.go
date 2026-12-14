// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// enhancedSecretMode overrides the generated Secret flag of a root setting.
type enhancedSecretMode int

const (
	enhancedSecretFromTable enhancedSecretMode = iota
	enhancedSecretYes
	enhancedSecretNo
)

// enhancedOverride is the hand-written part of a setting's schema, keyed in
// enhancedOverrides by its generated path. The zero value changes nothing.
type enhancedOverride struct {
	// Name replaces the attribute name derived from the key.
	Name string
	// Description replaces the generated description.
	Description string
	// Exclude, the reason, leaves a root setting out of the schema.
	Exclude string
	// Secret makes a root setting write-only, or readable again.
	Secret            enhancedSecretMode
	StringValidators  []validator.String
	Int64Validators   []validator.Int64
	Float64Validators []validator.Float64
	ListValidators    []validator.List
}

const (
	enhancedAnalyticsState = "Analytics state the plugin keeps for itself; it ignores what a save sends."
	enhancedTabOwnership   = "Records whether the plugin created the custom tab; the plugin's configuration page sets it."
)

// enhancedOverrides adjusts the generated schema. The plugin rewrites some
// values on save, so validators reject those Terraform would see change.
var enhancedOverrides = map[string]enhancedOverride{
	"AnalyticsForbiddenSinceLastSuccess":   {Exclude: enhancedAnalyticsState},
	"AnalyticsHasBeenConfigured":           {Exclude: enhancedAnalyticsState},
	"AnalyticsInstallId":                   {Exclude: enhancedAnalyticsState},
	"AnalyticsInstallSecret":               {Exclude: enhancedAnalyticsState},
	"AnalyticsLastPayloadJson":             {Exclude: enhancedAnalyticsState},
	"AnalyticsLastReportedAt":              {Exclude: enhancedAnalyticsState},
	"AnalyticsLastReportedJellyfinTarget":  {Exclude: enhancedAnalyticsState},
	"AnalyticsLastReportedJellyfinVersion": {Exclude: enhancedAnalyticsState},
	"AnalyticsLastReportedPluginVersion":   {Exclude: enhancedAnalyticsState},
	"CustomTagRuleKey":                     {Exclude: "The plugin mints this key and keeps the stored one on save."},

	"ActivityFeedCustomTabJeOwned":    {Exclude: enhancedTabOwnership},
	"BookmarksCustomTabJeOwned":       {Exclude: enhancedTabOwnership},
	"CalendarCustomTabJeOwned":        {Exclude: enhancedTabOwnership},
	"CatchUpCustomTabJeOwned":         {Exclude: enhancedTabOwnership},
	"DownloadsCustomTabJeOwned":       {Exclude: enhancedTabOwnership},
	"HiddenContentCustomTabJeOwned":   {Exclude: enhancedTabOwnership},
	"LeavingSoonPageCustomTabJeOwned": {Exclude: enhancedTabOwnership},
	"RecommendationsCustomTabJeOwned": {Exclude: enhancedTabOwnership},

	"DoesTheDogDieApiKey":          {Description: "API key for Does the Dog Die."},
	"JellyseerrApiKey":             {Description: "API key for Jellyseerr."},
	"LeavingSoonMaintainerrApiKey": {Description: "API key for Maintainerr, used by the leaving-soon features."},
	"MdblistApiKey":                {Description: "API key for MDBList."},
	"RadarrApiKey":                 {Description: "API key for Radarr."},
	"ReclaimerrToken":              {Description: "API token for Reclaimerr."},
	"ReviewTranslationApiKey":      {Description: "API key for the review translation service."},
	"ShokoApiKey":                  {Description: "API key for Shoko."},
	"SonarrApiKey":                 {Description: "API key for Sonarr."},
	"TMDB_API_KEY":                 {Description: "API key for TMDB."},
	// The instance lists hold each instance's API key, so the whole JSON is
	// write-only.
	"RadarrInstances": {Secret: enhancedSecretYes, Description: "Radarr instances as a JSON string, API keys included; the whole string is write-only."},
	"SonarrInstances": {Secret: enhancedSecretYes, Description: "Sonarr instances as a JSON string, API keys included; the whole string is write-only."},

	"StatusTagsJustAddedDays":  {Int64Validators: []validator.Int64{int64validator.Between(1, 365)}},
	"StatusTagsNewReleaseDays": {Int64Validators: []validator.Int64{int64validator.Between(1, 365)}},
	"CustomTagRules":           {ListValidators: []validator.List{listvalidator.SizeAtMost(20)}},
	"CustomTagRules.Match":     {StringValidators: []validator.String{stringvalidator.OneOf("tag", "collection")}},
}
