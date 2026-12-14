resource "jellyfin_plugin_repository" "jellyfin_enhanced" {
  name    = "Jellyfin Enhanced"
  url     = "https://raw.githubusercontent.com/n00bcodr/Jellyfin-Enhanced/main/manifest.json"
  enabled = true
}

# Leaving version unset installs the release this provider was tested against,
# in the build the server accepts.
resource "jellyfin_plugin" "jellyfin_enhanced" {
  name       = "Jellyfin Enhanced"
  repository = jellyfin_plugin_repository.jellyfin_enhanced
}

resource "jellyfin_restart" "jellyfin_enhanced" {
  triggers = {
    plugin_version = jellyfin_plugin.jellyfin_enhanced.installed_version
  }
}

resource "jellyfin_enhanced_plugin_configuration" "example" {
  plugin_id = jellyfin_plugin.jellyfin_enhanced.id

  toast_duration    = 3000
  elsewhere_enabled = true

  # Write-only (Terraform 1.11+): the key never reaches state. Bump the
  # version to send a rotated key.
  tmdb_api_key_wo         = var.tmdb_api_key
  tmdb_api_key_wo_version = 1

  depends_on = [jellyfin_restart.jellyfin_enhanced]
}

variable "tmdb_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}
