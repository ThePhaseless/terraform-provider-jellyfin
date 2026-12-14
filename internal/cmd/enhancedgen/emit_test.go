// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/want_gen.go.golden")

const golden = "testdata/want_gen.go.golden"

// generateFixture runs the CLI on the fixture tree into out and returns its
// exit code and stderr.
func generateFixture(t *testing.T, out string, extra ...string) (int, string) {
	t.Helper()
	env := filepath.Join(t.TempDir(), "version.env")
	if err := os.WriteFile(env, []byte("PLUGIN_NAME=JellyfinEnhanced\nENHANCED_PLUGIN_VERSION=1.2.3.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"-src", "testdata/src", "-version-file", env, "-out", out}, extra...), &stdout, &stderr)
	return code, stderr.String()
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEmitGolden(t *testing.T) {
	t.Parallel()

	out := filepath.Join(t.TempDir(), "gen.go")
	if code, stderr := generateFixture(t, out); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got := readFile(t, out)
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if want := readFile(t, golden); got != want {
		t.Errorf("generated file differs from %s; rerun with -update to see it:\n%s", golden, got)
	}
}

func TestGate(t *testing.T) {
	t.Parallel()

	want := readFile(t, golden)
	delayLine := "\t{Path: \"Delay\", Type: enhancedInt, Default: \"250\"},\n"
	if !strings.Contains(want, delayLine) {
		t.Fatalf("golden lacks %q", delayLine)
	}
	for _, tt := range []struct {
		name, existing string
		allow          bool
		code           int
		stderr         string
	}{
		{"unchanged", want, false, 0, ""},
		{"addition writes", strings.Replace(want, delayLine, "", 1), false, 0, ""},
		{"removal fails", strings.Replace(want, delayLine, delayLine+"\t{Path: \"Gone\", Type: enhancedBool},\n", 1), false, 1, "Gone (enhancedBool)"},
		{"type change fails", strings.Replace(want, delayLine, "\t{Path: \"Delay\", Type: enhancedString},\n", 1), false, 1, "Delay (enhancedString)"},
		{"removal with -allow-breaking writes", strings.Replace(want, delayLine, delayLine+"\t{Path: \"Gone\", Type: enhancedBool},\n", 1), true, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "gen.go")
			if err := os.WriteFile(out, []byte(tt.existing), 0o600); err != nil {
				t.Fatal(err)
			}
			var extra []string
			if tt.allow {
				extra = append(extra, "-allow-breaking")
			}
			code, stderr := generateFixture(t, out, extra...)
			if code != tt.code || !strings.Contains(stderr, tt.stderr) {
				t.Fatalf("exit %d, stderr %q; want exit %d naming %q", code, stderr, tt.code, tt.stderr)
			}
			wantFile := want
			if code != 0 {
				wantFile = tt.existing
			}
			if got := readFile(t, out); got != wantFile {
				t.Errorf("out file after exit %d:\n%s", code, got)
			}
		})
	}
}

func TestRunRejectsBadVersion(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	env := filepath.Join(dir, "version.env")
	if err := os.WriteFile(env, []byte("ENHANCED_PLUGIN_VERSION=1.0/../x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	out := filepath.Join(dir, "gen.go")
	if code := run([]string{"-src", "testdata/src", "-version-file", env, "-out", out}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "1.0/../x") {
		t.Fatalf("exit %d, stderr %q; want exit 1 naming the version", code, stderr.String())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("out file written for a bad version: %v", err)
	}
}
