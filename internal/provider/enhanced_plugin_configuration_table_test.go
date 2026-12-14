// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUnitEnhancedPropertiesTable(t *testing.T) {
	t.Parallel()

	if enhancedPluginGeneratedVersion == "" || len(enhancedProperties) == 0 {
		t.Fatalf("empty table: version %q, %d entries", enhancedPluginGeneratedVersion, len(enhancedProperties))
	}
	seen := map[string]enhancedType{}
	for i, p := range enhancedProperties {
		if i > 0 && enhancedProperties[i-1].Path >= p.Path {
			t.Errorf("%q is not sorted after %q, or repeats it", p.Path, enhancedProperties[i-1].Path)
		}
		if p.Type < enhancedBool || p.Type > enhancedUnsupported {
			t.Errorf("%q has unknown type %d", p.Path, p.Type)
		}
		if p.Default != "" && !json.Valid([]byte(p.Default)) {
			t.Errorf("%q has a default that is not JSON: %s", p.Path, p.Default)
		}
		if len(p.Enum) > 0 && p.Type != enhancedString {
			t.Errorf("%q has enum members on a non-string type", p.Path)
		}
		if p.Type == enhancedUnsupported && p.Note == "" {
			t.Errorf("%q is unsupported without a note", p.Path)
		}
		if parent, _, nested := cutLast(p.Path); nested {
			if pt, ok := seen[parent]; !ok || (pt != enhancedObject && pt != enhancedObjectList) {
				t.Errorf("%q comes before its parent object %q", p.Path, parent)
			}
			if p.Secret {
				t.Errorf("nested %q is marked secret; the heuristic covers root settings only", p.Path)
			}
		}
		seen[p.Path] = p.Type
	}
}

// cutLast splits a dotted path into its parent and last segment.
func cutLast(path string) (parent, last string, nested bool) {
	i := strings.LastIndexByte(path, '.')
	if i < 0 {
		return "", path, false
	}
	return path[:i], path[i+1:], true
}
