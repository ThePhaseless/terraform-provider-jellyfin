# Configure any plugin using raw JSON. With merge = true, keys left out of
# configuration_json keep their server values, so settings made on the plugin's
# page survive. The client secret goes through the write-only
# configuration_json_wo, so it never lands in plan or state.
# This example configures the SSO-Auth plugin, whose OIDC and SAML providers
# are maps keyed by provider name.
resource "jellyfin_plugin_repository" "sso" {
  name = "SSO-Auth"
  url  = "https://raw.githubusercontent.com/9p4/jellyfin-plugin-sso/manifest-release/manifest.json"
}

resource "jellyfin_plugin" "sso_auth" {
  name           = "SSO-Auth"
  repository_url = jellyfin_plugin_repository.sso.url
}

# Jellyfin loads a newly installed plugin, and serves its configuration, only
# after a restart.
resource "jellyfin_restart" "sso_auth" {
  triggers = {
    plugin_version = jellyfin_plugin.sso_auth.installed_version
  }
}

resource "jellyfin_plugin_configuration" "sso_auth" {
  plugin_id  = jellyfin_plugin.sso_auth.id
  depends_on = [jellyfin_restart.sso_auth]

  merge = true

  configuration_json = jsonencode({
    OidConfigs = {
      authelia = {
        OidClientId       = "jellyfin"
        OidEndpoint       = "https://auth.example.com"
        Enabled           = true
        EnableAllFolders  = true
        AdminRoles        = ["admin"]
        Roles             = ["user"]
        EnableFolderRoles = false
        FolderRoleMapping = []
      }
    }
  })

  configuration_json_wo = jsonencode({
    OidConfigs = { authelia = { OidSecret = var.oidc_client_secret } }
  })
  configuration_json_wo_version = 1
}

variable "oidc_client_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}
