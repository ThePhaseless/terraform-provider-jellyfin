// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

// Command enhancedgen writes the table of Jellyfin Enhanced settings that
// jellyfin_enhanced_plugin_configuration builds its schema from. It reads the
// plugin's C# configuration classes at the release pinned in
// supported_enhanced_plugin_version.env. Run it from the repository root;
// `make generate` does.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/release"
)

// maxBytes caps the download, the unpacked archive and each file read from it.
const maxBytes = 200 << 20

var versionRe = regexp.MustCompile(`^\d+(\.\d+){1,3}$`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("enhancedgen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	versionFile := flags.String("version-file", "internal/provider/supported_enhanced_plugin_version.env", "env file that pins ENHANCED_PLUGIN_VERSION")
	out := flags.String("out", "internal/provider/enhanced_plugin_configuration_gen.go", "generated Go file to write")
	src := flags.String("src", "", "read the C# sources from this local tree instead of downloading the release")
	allowBreaking := flags.Bool("allow-breaking", false, "write even when settings of the existing table disappear or change type")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if err := generate(filepath.Clean(*versionFile), filepath.Clean(*out), *src, *allowBreaking, stdout); err != nil {
		fmt.Fprintln(stderr, "enhancedgen:", err)
		return 1
	}
	return 0
}

func generate(versionFile, out, src string, allowBreaking bool, stdout io.Writer) error {
	env, err := os.ReadFile(versionFile)
	if err != nil {
		return err
	}
	version := release.FromEnv(string(env), "ENHANCED_PLUGIN_VERSION")
	if !validVersion(version) {
		return fmt.Errorf("%s: ENHANCED_PLUGIN_VERSION %q is not a dotted release number", versionFile, version)
	}
	var files map[string]string
	if src != "" {
		files, err = readSourceDir(filepath.Clean(src))
	} else {
		files, err = download(context.Background(), version)
	}
	if err != nil {
		return err
	}
	props, err := parse(files)
	if err != nil {
		return err
	}
	data, err := emit(version, props)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(out)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case bytes.Equal(old, data):
		return nil
	default:
		if gone := breaking(old, props); len(gone) > 0 && !allowBreaking {
			return fmt.Errorf("settings of %s are gone or retyped in Jellyfin Enhanced %s; rerun with -allow-breaking to accept:\n  %s",
				out, version, strings.Join(gone, "\n  "))
		}
	}
	if err := os.WriteFile(out, data, 0o644); err != nil { //nolint:gosec // generated source, as readable as the rest of the repository
		return err
	}
	_, err = fmt.Fprintf(stdout, "enhancedgen: wrote %s (%d settings, Jellyfin Enhanced %s)\n", out, len(props), version)
	return err
}

func validVersion(v string) bool {
	return versionRe.MatchString(v)
}

// keep reports whether an archive or tree path is a C# file of the plugin
// project, outside build output. Test projects sit in other directories.
func keep(path string) bool {
	if !strings.HasSuffix(path, ".cs") {
		return false
	}
	inPlugin := false
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case "Jellyfin.Plugin.JellyfinEnhanced":
			inPlugin = true
		case "bin", "obj":
			return false
		}
	}
	return inPlugin
}

// readSourceDir reads the plugin's C# files under dir, keyed by their path.
func readSourceDir(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !keep(path) {
			return err
		}
		b, err := os.ReadFile(path) //nolint:gosec // path comes from the developer's own -src flag
		files[path] = string(b)
		return err
	})
	return files, err
}

// download fetches the plugin source at tag version from GitHub and reads its
// C# files into memory.
func download(ctx context.Context, version string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	url := "https://codeload.github.com/n00bcodr/Jellyfin-Enhanced/tar.gz/refs/tags/" + version
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return readTarGz(resp.Body)
}

func readTarGz(r io.Reader) (map[string]string, error) {
	zr, err := gzip.NewReader(io.LimitReader(r, maxBytes))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(io.LimitReader(zr, maxBytes))
	files := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !keep(h.Name) {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if len(b) > maxBytes {
			return nil, fmt.Errorf("%s is larger than %d bytes", h.Name, maxBytes)
		}
		files[h.Name] = string(b)
	}
}
