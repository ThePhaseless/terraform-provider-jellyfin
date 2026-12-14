# Terraform Provider for Jellyfin

A [Terraform](https://www.terraform.io) provider for managing [Jellyfin](https://jellyfin.org/) media server instances.

## Features

- **User Management** — Create, update, and delete users with policy control
- **API Keys** — Create API keys for external applications
- **Library Management** — Configure media libraries with custom paths and options
- **Plugin Repositories** — Manage plugin repository sources
- **Plugin Installation** — Install and uninstall plugins from repositories
- **Plugin Configuration** — Universal plugin settings via JSON (supports SSO-Auth, and any other plugin)
- **JellyfinSecurity Plugin Configuration** — Typed settings for the JellyfinSecurity plugin
- **System Configuration** — Full server configuration management
- **Encoding Configuration** — Transcoding and hardware acceleration settings
- **Networking Configuration** — Ports, HTTPS, remote access, and proxy settings
- **Branding Configuration** — Login disclaimer, custom CSS, and splash screen
- **Live TV Configuration** — Tuner hosts, guide listing providers, and recording settings
- **Metadata Configuration** — Server-wide metadata settings
- **Scheduled Tasks** — Set the triggers of scheduled tasks
- **Server Restart** — Restart the server, for example to load newly installed plugins
- **Initial Setup** — Configure a fresh Jellyfin instance after installation
- **Data Sources** — Read server information and status

## Requirements

- [Terraform](https://developer.hashicorp.com/terraform/downloads) >= 1.0
- [Go](https://golang.org/doc/install) at or above the `go` line in `go.mod` to build the provider, and in `tools/go.mod` to run `make generate`
- A running Jellyfin server of the release the provider release supports

Each provider release supports one Jellyfin release, the latest when it was made, which its release title names (for example `v0.5.0 (Jellyfin 12.2)`); its release notes list the plugin builds it supports. Against another Jellyfin version the provider warns, and settings the two releases do not share may be ignored or rejected, so pick the provider release that matches your server.

## Versioning

The "Tested version release" workflow cuts a release when a supported-version file changes on main, or when a maintainer runs it from the Actions tab with Run workflow. It picks the release level from every commit since the last stable release. Pre-release tags such as `v0.11.0-rc1` don't count, and with no commit since that release it cuts nothing.

| Release | When |
|---|---|
| Major (**X**.0.0) | A breaking change once the provider is at 1.0 or later. The workflow stops, and a maintainer cuts the major by hand. |
| Minor (x.**Y**.0) | Support for a new Jellyfin release, any `feat` commit, or a breaking change while the major is 0. |
| Patch (x.y.**Z**) | Everything else: fixes (including `fix(deps)`), docs, CI and chores, a new plugin build that changes no schema (such as a JellyfinSecurity bump), and Jellyfin Enhanced regenerations that only add generated fields. A patch never changes the supported Jellyfin version. |

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/). A breaking change is a `type(scope)!:` subject or a `BREAKING CHANGE:` footer. In a squash merge, the PR title or any commit listed in the message body can carry `feat` or `!`.

Jellyfin Enhanced regenerations arrive as `chore:` commits and ship as a patch, because they only add attributes. Mark a regeneration that removes or renames a field with `!`.

Semantic Versioning lets a 0.x minor release break things, so before 1.0 a breaking change ships as a minor: a breaking change after v0.10.0 ships as v0.11.0.

To cut a major by hand, start from an up-to-date main:

```sh
scripts/release_changelog.sh X.0.0 "$(date -u +%F)"
git commit -m "chore: release vX.0.0" CHANGELOG.md
git tag vX.0.0
git push --atomic origin main vX.0.0
```

The pushed `v*` tag starts `release.yml`, which publishes the release.

The release step writes the "Supports" line in CHANGELOG.md from the supported-version files, so don't add one under Unreleased yourself.

## Quick Start

```hcl
terraform {
  required_providers {
    jellyfin = {
      source = "ThePhaseless/jellyfin"
    }
  }
}

provider "jellyfin" {
  endpoint = "http://localhost:8096"
  api_key  = var.jellyfin_api_key
}

# Read server info
data "jellyfin_system_info" "server" {}

# Create a user
resource "jellyfin_user" "viewer" {
  name             = "viewer"
  password         = "secret123"
  is_administrator = false
}

# Add a movie library
resource "jellyfin_library" "movies" {
  name            = "Movies"
  collection_type = "movies"
  paths           = ["/media/movies"]
}

# Add a plugin repository
resource "jellyfin_plugin_repository" "stable" {
  name    = "Jellyfin Stable"
  url     = "https://repo.jellyfin.org/files/plugin/manifest.json"
  enabled = true
}

# Configure the server
resource "jellyfin_system_configuration" "main" {
  server_name = "My Jellyfin"
}
```

## Authentication

The provider supports two authentication methods:

### API Key (Recommended)

```hcl
provider "jellyfin" {
  endpoint = "http://localhost:8096"
  api_key  = "your-api-key"
}
```

### Username/Password and Bootstrap

```hcl
provider "jellyfin" {
  endpoint = "http://localhost:8096"
  username = "admin"
  password = "password"
}
```

If the Jellyfin startup wizard has not been completed yet, configure the
provider with `username` and `password`. The provider uses them to create the
initial admin user, completes the wizard, and then authenticates with that user.
After bootstrap, either API key or username/password authentication can be used.

### Environment Variables

All provider attributes can be set via environment variables:

| Variable | Description |
|----------|-------------|
| `JELLYFIN_ENDPOINT` | Jellyfin server URL |
| `JELLYFIN_API_KEY` | API key for authentication |
| `JELLYFIN_USERNAME` | Username for authentication |
| `JELLYFIN_PASSWORD` | Password for authentication |

You can keep the provider block empty and rely entirely on `JELLYFIN_*`
environment variables for authentication, including bootstrap:

```hcl
provider "jellyfin" {}
```

## Universal Plugin Configuration

Any plugin can be configured using the `jellyfin_plugin_configuration` resource with JSON:

```hcl
# SSO-Auth Plugin Configuration
resource "jellyfin_plugin_configuration" "sso" {
  plugin_id = jellyfin_plugin.sso_auth.id
  merge     = true

  # SSO-Auth keys its providers by name.
  configuration_json = jsonencode({
    OidConfigs = {
      authelia = {
        OidClientId = "jellyfin"
        OidEndpoint = "https://auth.example.com"
        Enabled     = true
      }
    }
  })

  # Write-only: sent on every write, never stored in plan or state.
  configuration_json_wo = jsonencode({
    OidConfigs = { authelia = { OidSecret = var.oidc_secret } }
  })
  configuration_json_wo_version = 1
}
```

With `merge = true`, the provider reads the plugin's configuration and sets
only the keys you name, so settings made on the plugin's page stay. Declare
`oidc_secret` with `sensitive = true` and `ephemeral = true`.
`configuration_json_wo` needs Terraform 1.11 or later.

## Development

### Building

```shell
go install
```

This will build the provider and put the provider binary in the `$GOPATH/bin` directory.

### Testing

Start a local Jellyfin instance:

```shell
docker compose --env-file internal/provider/supported_jellyfin_version.env up -d
eval "$(./scripts/setup_jellyfin.sh | grep '^export ')"
```

Run acceptance tests:

```shell
TF_ACC=1 go test -v ./internal/provider/
```

In order to run the full suite of Acceptance tests, run `make testacc`.

`TestAccWireKeysMatchTheServer` checks every JSON key the provider writes against the OpenAPI document of that server; it is what catches a misspelt key, such as an acronym that needs a `wire.Key` override. `TestAccSecurityPluginWireKeysMatchThePlugin` does the same for JellyfinSecurity and runs with `JELLYFIN_RESTART_ACC=1`, as it installs the plugin and restarts the server.

*Note:* Acceptance tests create real resources on a Jellyfin server. They run against the local Jellyfin in Docker that `docker-compose.yml` starts and `scripts/setup_jellyfin.sh` prepares, as shown above.

### Linting

```shell
golangci-lint run
```

### Documentation

To generate or update documentation, run `make generate`.
