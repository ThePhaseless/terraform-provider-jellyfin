// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/ThePhaseless/terraform-provider-jellyfin/internal/wire"
)

// enhancedSecret is a root string setting sent only from its write-only
// attribute: Key is its JSON key, Name its attribute name without woSuffix.
type enhancedSecret struct{ Key, Name string }

const (
	enhancedDocumentNote    = " Settings left out keep their current values."
	enhancedRebuiltNote     = " Unset fields take the plugin default when Terraform creates this resource."
	enhancedElementsNote    = " Terraform owns each configured element; unset element fields take the plugin default on the next change."
	enhancedWriteOnlyReason = "write-only: apply sends it from the configuration"
)

// enhancedPlace is where an attribute sits, which decides its plan modifiers.
type enhancedPlace int

const (
	enhancedRoot   enhancedPlace = iota
	enhancedNested               // inside a root object, outside any list
	enhancedInList               // anywhere inside an element of a list of objects
)

// enhancedSchema returns the Jellyfin Enhanced settings as attributes, the
// wire options that map them to the plugin's keys, and the write-only secrets.
func enhancedSchema() (map[string]schema.Attribute, []wire.Option, []enhancedSecret) {
	return buildEnhancedSchema(enhancedProperties, enhancedOverrides)
}

type enhancedBuilder struct {
	children  map[string][]enhancedProperty
	overrides map[string]enhancedOverride
	opts      []wire.Option
	secrets   []enhancedSecret
}

func buildEnhancedSchema(props []enhancedProperty, overrides map[string]enhancedOverride) (map[string]schema.Attribute, []wire.Option, []enhancedSecret) {
	b := &enhancedBuilder{children: map[string][]enhancedProperty{}, overrides: overrides}
	for _, p := range props {
		parent, _ := enhancedSplit(p.Path)
		b.children[parent] = append(b.children[parent], p)
	}
	attrs := map[string]schema.Attribute{}
	for _, p := range b.children[""] {
		o := overrides[p.Path]
		secret := o.Secret == enhancedSecretYes || p.Secret && o.Secret != enhancedSecretNo
		switch {
		case o.Exclude != "", p.Type == enhancedUnsupported:
		case secret && p.Type == enhancedString:
			b.writeOnly(attrs, p, o)
		case secret:
			// Left out: only a string can be sent write-only, and a readable
			// attribute would put the secret in state.
		default:
			b.add(attrs, "", p, enhancedRoot)
		}
	}
	return attrs, b.opts, b.secrets
}

func (b *enhancedBuilder) attributes(attrPath, parent string, place enhancedPlace) map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{}
	for _, p := range b.children[parent] {
		b.add(attrs, attrPath, p, place)
	}
	return attrs
}

func (b *enhancedBuilder) add(attrs map[string]schema.Attribute, parentAttr string, p enhancedProperty, place enhancedPlace) {
	o := b.overrides[p.Path]
	if !enhancedOverrideFits(p.Type, o) {
		panic(fmt.Sprintf("override %s: its validators do not fit the setting's type", p.Path))
	}
	_, key := enhancedSplit(p.Path)
	name := enhancedName(p.Path, o)
	claimEnhancedName(attrs, p.Path, name)
	attrPath := name
	if parentAttr != "" {
		attrPath = parentAttr + "." + name
	}
	if wire.KeyOf(name) != key {
		b.opts = append(b.opts, wire.Key(attrPath, key))
	}
	desc := o.Description
	if desc == "" {
		desc = "Jellyfin Enhanced setting `" + p.Path + "`." + enhancedDefaultSentence(p.Default)
	}
	inList := place == enhancedInList

	switch p.Type {
	case enhancedBool:
		if inList {
			attrs[name] = elementBool(desc)
		} else {
			attrs[name] = optionalBool(desc)
		}
	case enhancedInt:
		a := optionalInt(desc)
		if inList {
			a = elementInt(desc)
		}
		a.Validators = o.Int64Validators
		attrs[name] = a
	case enhancedFloat:
		a := optionalFloat(desc)
		if inList {
			a = elementFloat(desc)
		}
		a.Validators = o.Float64Validators
		attrs[name] = a
	case enhancedString:
		a := optionalString(desc)
		if len(p.Enum) > 0 {
			a = optionalEnum(desc, p.Enum...)
		}
		if inList {
			a.PlanModifiers = nil
		}
		a.Validators = append(a.Validators, o.StringValidators...)
		attrs[name] = a
	case enhancedStringList, enhancedIntList:
		a := optionalStringList(desc)
		if p.Type == enhancedIntList {
			a = optionalIntList(desc)
		}
		if inList {
			a.PlanModifiers = nil
		}
		a.Validators = o.ListValidators
		attrs[name] = a
	case enhancedObject:
		childPlace := enhancedNested
		switch place {
		case enhancedRoot:
			desc += enhancedDocumentNote
			b.opts = append(b.opts, wire.Document(key))
		case enhancedNested:
			desc += enhancedRebuiltNote
		case enhancedInList:
			childPlace = enhancedInList
		}
		a := schema.SingleNestedAttribute{
			Attributes:          b.attributes(attrPath, p.Path, childPlace),
			Description:         desc,
			MarkdownDescription: desc,
			Optional:            true,
			Computed:            true,
		}
		if !inList {
			a.PlanModifiers = []planmodifier.Object{objectplanmodifier.UseStateForUnknown()}
		}
		attrs[name] = a
	case enhancedObjectList:
		desc += enhancedElementsNote
		a := schema.ListNestedAttribute{
			NestedObject:        schema.NestedAttributeObject{Attributes: b.attributes(attrPath, p.Path, enhancedInList)},
			Description:         desc,
			MarkdownDescription: desc,
			Optional:            true,
			Computed:            true,
			Validators:          o.ListValidators,
		}
		if place == enhancedRoot {
			a.PlanModifiers = []planmodifier.List{listplanmodifier.UseStateForUnknown()}
		}
		attrs[name] = a
	default:
		panic(fmt.Sprintf("%s: a nested setting of type %d has no attribute", p.Path, p.Type))
	}
}

// writeOnly adds a root string secret as name_wo and name_wo_version, sent
// under its key on create and whenever the version changes.
func (b *enhancedBuilder) writeOnly(attrs map[string]schema.Attribute, p enhancedProperty, o enhancedOverride) {
	if !enhancedOverrideFits(p.Type, o) {
		panic(fmt.Sprintf("override %s: its validators do not fit the setting's type", p.Path))
	}
	name := enhancedName(p.Path, o)
	wo, version := name+woSuffix, name+woVersionSuffix
	claimEnhancedName(attrs, p.Path, wo)
	claimEnhancedName(attrs, p.Path, version)
	desc := o.Description
	if desc == "" {
		desc = "Jellyfin Enhanced setting `" + p.Path + "`."
	}
	desc += fmt.Sprintf(" Write-only, never stored in plan or state. Sent on create and whenever `%s` changes; otherwise the plugin keeps what it has. An empty string clears it.", version) +
		woHidesDrift + " Requires Terraform 1.11 or later."
	attrs[wo] = schema.StringAttribute{
		Description:         desc,
		MarkdownDescription: desc,
		Optional:            true,
		Sensitive:           true,
		WriteOnly:           true,
		Validators:          append([]validator.String{stringvalidator.AlsoRequires(path.MatchRoot(version))}, o.StringValidators...),
	}
	attrs[version] = woVersionAttribute(wo)
	b.opts = append(b.opts, wire.Elsewhere(wo, enhancedWriteOnlyReason), wire.Elsewhere(version, enhancedWriteOnlyReason))
	b.secrets = append(b.secrets, enhancedSecret{Key: p.Path, Name: name})
}

func claimEnhancedName(attrs map[string]schema.Attribute, settingPath, name string) {
	if _, taken := attrs[name]; taken {
		panic(fmt.Sprintf("%s maps to attribute %s, which another setting has; give one a Name override", settingPath, name))
	}
}

// enhancedOverrideFits reports whether the override's validators match the
// attribute type t maps to.
func enhancedOverrideFits(t enhancedType, o enhancedOverride) bool {
	return (len(o.StringValidators) == 0 || t == enhancedString) &&
		(len(o.Int64Validators) == 0 || t == enhancedInt) &&
		(len(o.Float64Validators) == 0 || t == enhancedFloat) &&
		(len(o.ListValidators) == 0 || t == enhancedStringList || t == enhancedIntList || t == enhancedObjectList)
}

// enhancedSplit splits a table path into its parent path and its own key.
func enhancedSplit(p string) (parent, key string) {
	i := strings.LastIndexByte(p, '.')
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

// enhancedName is the attribute name of the setting at path p.
func enhancedName(p string, o enhancedOverride) string {
	if o.Name != "" {
		return o.Name
	}
	_, key := enhancedSplit(p)
	return enhancedAttrName(key)
}

// enhancedAttrName converts a C# key to snake case: each part between
// underscores splits into words as \d+[A-Za-z](?![a-z]) | \d+ |
// [A-Z]+(?![a-z]) | [A-Z]?[a-z]+ would match them, so ShowHDRTag gives
// show_hdr_tag and Enable4KRequests gives enable_4k_requests.
func enhancedAttrName(key string) string {
	isDigit := func(c byte) bool { return '0' <= c && c <= '9' }
	isUpper := func(c byte) bool { return 'A' <= c && c <= 'Z' }
	isLower := func(c byte) bool { return 'a' <= c && c <= 'z' }
	var words []string
	for i := 0; i < len(key); {
		j := i
		c := key[i]
		switch {
		case isDigit(c):
			for j < len(key) && isDigit(key[j]) {
				j++
			}
			if j < len(key) && (isUpper(key[j]) || isLower(key[j])) && (j+1 == len(key) || !isLower(key[j+1])) {
				j++
			}
		case isUpper(c):
			for j < len(key) && isUpper(key[j]) {
				j++
			}
			if j < len(key) && isLower(key[j]) {
				// The last capital starts the next word.
				if j--; j == i {
					j++
					for j < len(key) && isLower(key[j]) {
						j++
					}
				}
			}
		case isLower(c):
			for j < len(key) && isLower(key[j]) {
				j++
			}
		default: // the underscores between parts
			i++
			continue
		}
		words = append(words, strings.ToLower(key[i:j]))
		i = j
	}
	return strings.Join(words, "_")
}

// enhancedDefaultSentence renders the C# default, a JSON literal, for a
// description, leaving out empty ones and those too long to read inline.
func enhancedDefaultSentence(def string) string {
	switch {
	case def == "" || def == "null" || def == `""`:
		return ""
	case len(def) > 80 || strings.ContainsAny(def, "\r\n"):
		return " Plugin default: see the plugin."
	}
	run, longest := 0, 0
	for _, c := range def {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	if longest == 0 {
		return " Plugin default: `" + def + "`."
	}
	// A code span needs a fence longer than any backtick run inside it.
	fence := strings.Repeat("`", longest+1)
	return " Plugin default: " + fence + " " + def + " " + fence + "."
}
