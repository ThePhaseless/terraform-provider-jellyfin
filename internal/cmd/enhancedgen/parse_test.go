// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"reflect"
	"strings"
	"testing"
)

func TestParseFixture(t *testing.T) {
	t.Parallel()

	files, err := readSourceDir("testdata/src")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parse(files)
	if err != nil {
		t.Fatal(err)
	}
	want := []property{
		{Path: "Counts", Type: "Unsupported", Note: "unsupported C# type Dictionary<string,int>"},
		{Path: "Delay", Type: "Int", Default: "250"},
		{Path: "Greeting", Type: "String", Default: `"Hi \"there\" { not a block }"`},
		{Path: "Maybe", Type: "Bool"},
		{Path: "Panel", Type: "Object", Default: "null"},
		{Path: "Panel.Margins", Type: "Object"},
		{Path: "Panel.Margins.Sides", Type: "StringList", Default: "[]"},
		{Path: "Panel.Margins.Top", Type: "Int"},
		{Path: "Panel.Title", Type: "String", Default: `"Panel"`},
		{Path: "Path", Type: "String", Default: `"C:\\Media\\\"quoted\""`},
		{Path: "Ports", Type: "IntList", Default: "[]"},
		{Path: "Ratio", Type: "Float", Default: "0.5"},
		{Path: "RenamedFlag", Type: "Bool", Default: "true"},
		{Path: "Rules", Type: "ObjectList"},
		{Path: "Rules.Enabled", Type: "Bool", Default: "true"},
		{Path: "Rules.Key", Type: "String", Default: `""`},
		{Path: "Rules.Margins", Type: "Object"},
		{Path: "Rules.Margins.Sides", Type: "StringList", Default: "[]"},
		{Path: "Rules.Margins.Top", Type: "Int"},
		{Path: "Rules.Name", Type: "String", Default: `""`},
		{Path: "ServerKeys", Type: "StringList", Default: "[]", Secret: true},
		{Path: "ServiceToken", Type: "String", Secret: true},
		{Path: "Stamp", Type: "Int", Default: "1000"},
		{Path: "Style", Type: "String", Enum: []string{"Plain", "Fancy"}},
		{Path: "TMDB_API_KEY", Type: "String", Default: `""`, Secret: true},
	}
	if !reflect.DeepEqual(got, want) {
		var b strings.Builder
		for _, p := range got {
			b.WriteString(emitEntry(p) + "\n")
		}
		t.Errorf("parse(testdata/src) =\n%s", b.String())
	}
}

// config wraps members in a PluginConfiguration class, with extra types after it.
func config(members, types string) map[string]string {
	return map[string]string{"a/Jellyfin.Plugin.JellyfinEnhanced/C.cs": "namespace N {\npublic class PluginConfiguration {\n" + members + "\n}\n" + types + "\n}\n"}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, members, types, want string
	}{
		{"unknown json attribute", `[JsonInclude] public bool A { get; set; }`, "", "JsonInclude"},
		{"conditional json ignore", `[JsonIgnore(Condition = JsonIgnoreCondition.Never)] public bool A { get; set; }`, "", "JsonIgnore"},
		{"unsupported nested type", `public Box B { get; set; }`, `public class Box { public Dictionary<string, int> M { get; set; } }`, "B.M"},
		{"class cycle", `public Box B { get; set; }`, `public class Box { public List<Box> Kids { get; set; } }`, "cycle"},
		{"duplicate class", `public Box B { get; set; }`, `public class Box { } public class Box { }`, "defined 2 times"},
		{"bad json key", `[JsonPropertyName("bad-key")] public bool A { get; set; }`, "", "bad-key"},
		{"duplicate json key", `[JsonPropertyName("B")] public bool A { get; set; } public bool B { get; set; }`, "", "B"},
		{"unterminated comment", `/* public bool A { get; set; }`, "", "comment"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parse(config(tt.members, tt.types))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("parse error = %v, want one naming %q", err, tt.want)
			}
		})
	}

	if _, err := parse(map[string]string{"x/Jellyfin.Plugin.JellyfinEnhanced/C.cs": "class Other {}"}); err == nil {
		t.Error("parse without PluginConfiguration: want an error")
	}
}

func TestParseSkipsNonSettings(t *testing.T) {
	t.Parallel()

	got, err := parse(config(`
		public PluginConfiguration() : base() { A = true; Items = new List<Item> { new Item { Name = "x" } }; this.B = 2; C = Compute(); }
		public bool A { get; set; } = false;
		public int B { get; set; }
		public string C { get; set; } = "kept only without the constructor";
		public List<Item> Items { get; set; } = new List<Item>();
		public static bool S { get; set; }
		public bool G { get; }
		public bool P { get; private set; }
		public bool I { get; init; }
		[XmlIgnore] public bool X { get; set; }
		public bool E => A;
		private bool Q { get; set; }
		public string Text = "a field";
		public string M() { return "{"; }`,
		`public class Item { public string Name { get; set; } = "n"; public string Key { get; set; } }`))
	if err != nil {
		t.Fatal(err)
	}
	want := []property{
		{Path: "A", Type: "Bool", Default: "true"},
		{Path: "B", Type: "Int", Default: "2"},
		{Path: "C", Type: "String"},
		{Path: "Items", Type: "ObjectList"},
		{Path: "Items.Key", Type: "String"},
		{Path: "Items.Name", Type: "String", Default: `"n"`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parse = %#v\nwant %#v", got, want)
	}
}

func TestParseDefault(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		expr string
		list bool
		want string
	}{
		{"true", false, "true"},
		{"false", false, "false"},
		{"null", false, "null"},
		{"-3", false, "-3"},
		{"1_000L", false, "1000"},
		{"0.5f", false, "0.5"},
		{"2.0d", false, "2.0"},
		{"10m", false, "10"},
		{`"a\tb\u00e9\\"`, false, `"a\tbé\\"`},
		{`"<b>&"`, false, `"<b>&"`},
		{`@"C:\x""y"""`, false, `"C:\\x\"y\""`},
		{"string.Empty", false, `""`},
		{"String.Empty", false, `""`},
		{"new List<string>()", true, "[]"},
		{"new()", true, "[]"},
		{"Array.Empty<int>()", true, "[]"},
		{"new string[0]", true, "[]"},
		{"new()", false, ""},
		{"new List<string> { \"a\" }", true, ""},
		{`$"x{y}"`, false, ""},
		{`"a" + "b"`, false, ""},
		{"Other.Constant", false, ""},
		{"0x10", false, ""},
	} {
		if got := parseDefault(tt.expr, tt.list); got != tt.want {
			t.Errorf("parseDefault(%q, %v) = %q, want %q", tt.expr, tt.list, got, tt.want)
		}
	}
}

func TestIsSecret(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		"TMDB_API_KEY":     true,
		"ReclaimerrToken":  true,
		"SonarrApiKeys":    true,
		"CustomTagRuleKey": true,
		"AdminPassword":    true,
		"OAuthCredential":  true,
		"ClientSecret":     true,
		"ShokoShowCredits": false,
		"KeyboardEnabled":  false,
		"ToastDuration":    false,
	} {
		if got := isSecret(name); got != want {
			t.Errorf("isSecret(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestLexKeepsOffsetsAndMasksLiterals(t *testing.T) {
	t.Parallel()

	src := "a = \"x // y /* z\"; // gone {\nb = @\"p\"\"{\"; /* gone\n } */ c = '{'; d = $\"{e + \"}\"}\";\n#region r {\nf = '\\''; g = $@\"{{{h}\"; i = @\"\"\"{\"\" }\"; j = \"\"\"raw \" { \"\"\";"
	code, masked, err := lex(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != len(src) || len(masked) != len(src) {
		t.Fatalf("lengths %d, %d; want %d", len(code), len(masked), len(src))
	}
	if strings.Contains(code, "gone") || strings.Contains(code, "region") {
		t.Errorf("comments or directives left in code: %q", code)
	}
	if !strings.Contains(code, `"x // y /* z"`) || !strings.Contains(code, `@"p""{"`) {
		t.Errorf("string literals changed in code: %q", code)
	}
	for _, kept := range []string{"b = ", "c = ", "f = ", "i = ", "j = "} {
		if !strings.Contains(masked, kept) {
			t.Errorf("code %q masked as part of a literal: %q", kept, masked)
		}
	}
	if strings.ContainsAny(masked, "{}") {
		t.Errorf("braces left in masked literals: %q", masked)
	}
	if strings.Count(masked, "\n") != strings.Count(src, "\n") {
		t.Errorf("masked lost newlines: %q", masked)
	}
}

func TestValidVersion(t *testing.T) {
	t.Parallel()

	for v, want := range map[string]bool{
		"12.19.0.0": true,
		"1.2":       true,
		"1.2.3":     true,
		"1":         false,
		"1.2.3.4.5": false,
		"v1.2":      false,
		"1.0/../x":  false,
		"":          false,
		"1.2\n":     false,
	} {
		if got := validVersion(v); got != want {
			t.Errorf("validVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestReadTarGzKeepsPluginSources(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, name := range []string{
		"r-1/Jellyfin.Plugin.JellyfinEnhanced/Configuration/A.cs",
		"r-1/Jellyfin.Plugin.JellyfinEnhanced/obj/B.cs",
		"r-1/Jellyfin.Plugin.JellyfinEnhanced/bin/C.cs",
		"r-1/Jellyfin.Plugin.JellyfinEnhanced/README.md",
		"r-1/tests/Jellyfin.Plugin.JellyfinEnhanced.Tests/D.cs",
		"r-1/tests/backend/E.cs",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 2, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("//")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := readTarGz(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"r-1/Jellyfin.Plugin.JellyfinEnhanced/Configuration/A.cs": "//"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("readTarGz = %v, want %v", got, want)
	}
}
