// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

// enhancedType is the kind of value a Jellyfin Enhanced setting holds, as
// internal/cmd/enhancedgen maps it from the plugin's C# type.
type enhancedType int

const (
	enhancedBool enhancedType = iota
	enhancedInt
	enhancedFloat
	enhancedString
	enhancedStringList
	enhancedIntList
	enhancedObject
	enhancedObjectList
	// enhancedUnsupported marks a root setting whose C# type has no Terraform
	// mapping; the schema leaves it out.
	enhancedUnsupported
)

// enhancedProperty is one line of the generated enhancedProperties table: a
// setting of the plugin's configuration class at the pinned release.
type enhancedProperty struct {
	// Path is the dotted chain of JSON keys from the configuration root. The
	// children of a list of objects sit under the list's own path.
	Path string
	Type enhancedType
	// Default is the C# default as a JSON literal, or "" when the source sets
	// none the generator recognises.
	Default string
	// Secret is set on root settings whose name looks like a credential.
	Secret bool
	// Enum lists the members of a C# enum type, sent as strings.
	Enum []string
	// Note explains an entry, such as the C# type of an unsupported one.
	Note string
}
