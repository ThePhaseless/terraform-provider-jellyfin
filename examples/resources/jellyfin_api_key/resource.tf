resource "jellyfin_api_key" "example" {
  app_name = "my-application"
}

output "api_key" {
  value     = jellyfin_api_key.example.access_token
  sensitive = true
}

# Keep the token out of state; read it with the jellyfin_api_key ephemeral resource.
resource "jellyfin_api_key" "without_token" {
  app_name           = "my-other-application"
  store_access_token = false
}
