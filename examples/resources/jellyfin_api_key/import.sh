# An API key is imported by its app name, or by its access token when several keys share the app name.
# A key whose token stays out of state is imported by its `sha256:` ID, so the token never reaches state.
terraform import jellyfin_api_key.example "my-application"
terraform import jellyfin_api_key.example <access-token>
terraform import jellyfin_api_key.example "sha256:<access-token-sha256>"
