# License headers for `make generate` (tools/tools.go runs copywrite with this file).
schema_version = 1

project {
  license          = "MPL-2.0"
  copyright_holder = "ThePhaseless"
  copyright_year   = 2026

  header_ignore = [
    # examples used within documentation (prose)
    "examples/**",

    # golangci-lint tooling configuration
    ".golangci.yml",

    # GoReleaser tooling configuration
    ".goreleaser.yml",
  ]
}
