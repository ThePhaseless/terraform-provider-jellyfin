resource "jellyfin_api_key" "app" {
  app_name           = "example-app"
  store_access_token = false
}

# Opened when Terraform needs the token, in plan or apply; the token never reaches plan or state.
ephemeral "jellyfin_api_key" "app" {
  access_token_sha256 = jellyfin_api_key.app.access_token_sha256
}

# For example, pass it to a write-only argument of another provider.
resource "aws_secretsmanager_secret_version" "jellyfin_api_key" {
  secret_id                = "jellyfin-api-key"
  secret_string_wo         = ephemeral.jellyfin_api_key.app.access_token
  secret_string_wo_version = 1
}
