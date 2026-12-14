// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// property is one setting of the configuration class: a row of the table.
type property struct {
	Path    string
	Type    string // Bool, Int, Float, String, StringList, IntList, Object, ObjectList or Unsupported
	Default string // a JSON literal, or "" when unknown
	Secret  bool
	Enum    []string
	Note    string
}

var (
	identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	typeRe  = regexp.MustCompile(`\b(class|struct|record|interface|enum)\s+([A-Za-z_]\w*)`)
	// headRe matches the part of a property before its accessor block.
	headRe       = regexp.MustCompile(`(?s)^((?:\w+\s+)*?)([A-Za-z_][\w.]*(?:\s*<.*>)?(?:\s*\[\s*\])*\s*\??)\s+([A-Za-z_]\w*)\s*$`)
	ctorRe       = regexp.MustCompile(`(?s)^(?:\w+\s+)*([A-Za-z_]\w*)\s*\(\s*\)\s*(?::\s*(?:base|this)\s*\(.*\))?\s*$`)
	assignRe     = regexp.MustCompile(`(?s)^\s*(?:this\s*\.\s*)?([A-Za-z_]\w*)\s*=([^=>].*)$`)
	attrRe       = regexp.MustCompile(`(?s)^\s*(?:\w+\s*:\s*)?([\w.]+)\s*(?:\((.*)\))?\s*$`)
	genRe        = regexp.MustCompile(`^([\w.]+)<(.+)>$`)
	numRe        = regexp.MustCompile(`^-?[0-9][0-9_]*(\.[0-9][0-9_]*)?([eE][+-]?[0-9]+)?[LlUuFfDdMm]*$`)
	staticRe     = regexp.MustCompile(`\bstatic\s+$`)
	getRe        = regexp.MustCompile(`\bget\b`)
	setRe        = regexp.MustCompile(`\bset\b`)
	restrictedRe = regexp.MustCompile(`\b(private|protected|internal)\s+(get|set)\b|\binit\b`)
	emptyRe      = regexp.MustCompile(`^(new\s*\(\s*\)|new\s+[\w.]+\s*<.*>\s*\(\s*\)|Array\.Empty\s*<.*>\s*\(\s*\)|new\s+[\w.]+\s*\[\s*0\s*\])$`)
)

// isSecret reports whether a root setting's name looks like a credential.
func isSecret(name string) bool {
	n := strings.ToLower(strings.ReplaceAll(name, "_", ""))
	for _, s := range []string{"apikey", "token", "secret", "password", "passwd", "credential"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return strings.HasSuffix(n, "key") || strings.HasSuffix(n, "keys")
}

// lex blanks comments and preprocessor lines in src (code), and also the inside
// of every string and char literal (masked). Both keep src's byte offsets and
// newlines, so structure found in masked can be sliced out of code.
func lex(src string) (code, masked string, err error) {
	c, m := []byte(src), []byte(src)
	blank := func(b []byte, from, to int) {
		for k := from; k < to; k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	lineStart := true
	for i := 0; i < len(src); {
		ch := src[i]
		switch {
		case ch == '#' && lineStart:
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			blank(c, i, i+end)
			blank(m, i, i+end)
			i += end
			continue
		case strings.HasPrefix(src[i:], "//"):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			blank(c, i, i+end)
			blank(m, i, i+end)
			i += end
			continue
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return "", "", fmt.Errorf("unterminated block comment at byte %d", i)
			}
			blank(c, i, i+end+4)
			blank(m, i, i+end+4)
			i += end + 4
			continue
		}
		end, open, ok, err := literal(src, i)
		if err != nil {
			return "", "", err
		}
		if ok {
			blank(m, open+1, end-1)
			i = end
			lineStart = false
			continue
		}
		if ch == '\n' {
			lineStart = true
		} else if ch != ' ' && ch != '\t' && ch != '\r' {
			lineStart = false
		}
		i++
	}
	return string(c), string(m), nil
}

// literal reports whether a string or char literal starts at i, and returns
// the offset just past it and the offset of its opening quote.
func literal(src string, i int) (end, open int, ok bool, err error) {
	if src[i] == '\'' {
		j := i + 1
		if j < len(src) && src[j] == '\\' {
			j += 2
			for j < len(src) && src[j] != '\'' && src[j] != '\n' {
				j++
			}
		} else {
			j++
		}
		if j >= len(src) || src[j] != '\'' {
			return 0, 0, false, fmt.Errorf("bad char literal at byte %d", i)
		}
		return j + 1, i, true, nil
	}
	q := i
	for q < len(src) && q-i < 2 && (src[q] == '$' || src[q] == '@') {
		q++
	}
	if q >= len(src) || src[q] != '"' {
		return 0, 0, false, nil
	}
	if q > i && i > 0 && (isIdent(src[i-1])) {
		return 0, 0, false, nil
	}
	prefix := src[i:q]
	verbatim, interp := strings.Contains(prefix, "@"), strings.Contains(prefix, "$")
	if n := len(src[q:]) - len(strings.TrimLeft(src[q:], `"`)); n >= 3 && !verbatim {
		closing := strings.Index(src[q+n:], strings.Repeat(`"`, n))
		if closing < 0 {
			return 0, 0, false, fmt.Errorf("unterminated raw string at byte %d", i)
		}
		return q + n + closing + n, q, true, nil
	}
	for j := q + 1; j < len(src); j++ {
		switch ch := src[j]; {
		case ch == '\\' && !verbatim:
			j++
		case ch == '"' && verbatim && j+1 < len(src) && src[j+1] == '"':
			j++
		case ch == '"':
			return j + 1, q, true, nil
		case ch == '\n' && !verbatim:
			return 0, 0, false, fmt.Errorf("unterminated string at byte %d", i)
		case ch == '{' && interp:
			if j+1 < len(src) && src[j+1] == '{' {
				j++
				continue
			}
			if j, err = holeEnd(src, j); err != nil {
				return 0, 0, false, err
			}
		}
	}
	return 0, 0, false, fmt.Errorf("unterminated string at byte %d", i)
}

// holeEnd returns the offset of the brace that closes the interpolation hole
// opened at i.
func holeEnd(src string, i int) (int, error) {
	depth := 0
	for j := i; j < len(src); j++ {
		end, _, ok, err := literal(src, j)
		if err != nil {
			return 0, err
		}
		if ok {
			j = end - 1
			continue
		}
		switch src[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j, nil
			}
		}
	}
	return 0, fmt.Errorf("unterminated interpolation at byte %d", i)
}

func isIdent(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// match returns the offset of the bracket that closes the one at open in
// masked text.
func match(m string, open int) (int, error) {
	o, c := m[open], map[byte]byte{'{': '}', '[': ']', '(': ')'}[m[open]]
	depth := 0
	for j := open; j < len(m); j++ {
		switch m[j] {
		case o:
			depth++
		case c:
			depth--
			if depth == 0 {
				return j, nil
			}
		}
	}
	return 0, fmt.Errorf("unbalanced %q at byte %d", o, open)
}

type source struct{ name, code, masked string }

type typeDef struct {
	src            *source
	name, kind     string
	base           string
	static         bool
	bodyStart, end int // the body lies between the braces at bodyStart and end
}

type parser struct {
	types map[string][]*typeDef
}

// member is one property of a class as declared, before its type is mapped.
type member struct {
	name, key, typ string
	def            string
}

// parse reads the configuration class PluginConfiguration and every class it
// reaches from the C# files, and returns its settings sorted by path.
func parse(files map[string]string) ([]property, error) {
	p := &parser{types: map[string][]*typeDef{}}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		code, masked, err := lex(files[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := p.index(&source{name: name, code: code, masked: masked}); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	root, err := p.class("PluginConfiguration")
	if err != nil {
		return nil, err
	}
	var out []property
	if err := p.walk(root, "", []string{root.name}, &out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	for i := 1; i < len(out); i++ {
		if out[i].Path == out[i-1].Path {
			return nil, fmt.Errorf("setting %s is declared twice", out[i].Path)
		}
	}
	return out, nil
}

// index records every type declared in s.
func (p *parser) index(s *source) error {
	for _, loc := range typeRe.FindAllStringSubmatchIndex(s.masked, -1) {
		kind, name := s.masked[loc[2]:loc[3]], s.masked[loc[4]:loc[5]]
		open := strings.IndexAny(s.masked[loc[1]:], "{;")
		if open < 0 || s.masked[loc[1]+open] == ';' {
			continue
		}
		open += loc[1]
		end, err := match(s.masked, open)
		if err != nil {
			return err
		}
		td := &typeDef{src: s, name: name, kind: kind, bodyStart: open, end: end}
		if decl := strings.TrimSpace(s.masked[loc[5]:open]); strings.HasPrefix(decl, ":") {
			td.base = strings.TrimSpace(strings.FieldsFunc(decl[1:], func(r rune) bool { return r == ',' || r == '<' || r == '{' })[0])
		}
		before := s.masked[:loc[0]]
		td.static = staticRe.MatchString(before[strings.LastIndexAny(before, "{};]")+1:])
		p.types[name] = append(p.types[name], td)
	}
	return nil
}

// lookup returns the type called name, nil when none exists, or an error when
// several do.
func (p *parser) lookup(name string) (*typeDef, error) {
	defs := p.types[name]
	switch {
	case len(defs) == 0:
		return nil, nil
	case len(defs) > 1:
		return nil, fmt.Errorf("type %s is defined %d times", name, len(defs))
	}
	return defs[0], nil
}

func (p *parser) class(name string) (*typeDef, error) {
	td, err := p.lookup(name)
	if err == nil && (td == nil || td.kind != "class") {
		err = fmt.Errorf("class %s not found", name)
	}
	return td, err
}

// walk appends the settings of class td under prefix, recursing into nested
// classes. stack holds the classes on the current path, to catch cycles.
func (p *parser) walk(td *typeDef, prefix string, stack []string, out *[]property) error {
	members, err := p.members(td, nil)
	if err != nil {
		return err
	}
	for _, m := range members {
		path := prefix + m.key
		prop := property{Path: path, Default: m.def}
		child, enum, err := p.resolve(m.typ, &prop)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		prop.Enum = enum
		if prop.Type == "Unsupported" {
			if prefix != "" {
				return fmt.Errorf("%s: unsupported C# type %s inside a nested class", path, m.typ)
			}
			prop.Note = "unsupported C# type " + m.typ
		}
		prop.Secret = prefix == "" && isSecret(m.key)
		*out = append(*out, prop)
		if child == nil {
			continue
		}
		for _, s := range stack {
			if s == child.name {
				return fmt.Errorf("%s: class cycle through %s", path, child.name)
			}
		}
		if err := p.walk(child, path+".", append(stack[:len(stack):len(stack)], child.name), out); err != nil {
			return err
		}
	}
	return nil
}

// resolve maps C# type typ onto prop.Type. It returns the class to recurse
// into for objects and lists of objects, and the members of an enum.
func (p *parser) resolve(typ string, prop *property) (*typeDef, []string, error) {
	t := strings.TrimSuffix(typ, "?")
	elem, list := "", false
	if strings.HasSuffix(t, "[]") {
		elem, list = strings.TrimSuffix(t, "[]"), true
	} else if g := genRe.FindStringSubmatch(t); g != nil {
		switch lastSegment(g[1]) {
		case "List", "IList", "IEnumerable", "ICollection":
			elem, list = g[2], true
		default:
			prop.Type = "Unsupported"
			return nil, nil, nil
		}
	}
	if list {
		switch elem = strings.TrimSuffix(elem, "?"); elem {
		case "string":
			prop.Type = "StringList"
		case "int", "long", "short", "byte":
			prop.Type = "IntList"
		default:
			td, err := p.lookup(lastSegment(elem))
			if err != nil {
				return nil, nil, err
			}
			if td == nil || td.kind != "class" || td.static {
				prop.Type = "Unsupported"
				return nil, nil, nil
			}
			prop.Type = "ObjectList"
			return td, nil, nil
		}
		return nil, nil, nil
	}
	switch t {
	case "bool":
		prop.Type = "Bool"
	case "int", "long", "short", "byte":
		prop.Type = "Int"
	case "double", "float", "decimal":
		prop.Type = "Float"
	case "string":
		prop.Type = "String"
	default:
		td, err := p.lookup(lastSegment(t))
		if err != nil {
			return nil, nil, err
		}
		switch {
		case td != nil && td.kind == "enum":
			prop.Type = "String"
			enum, err := enumMembers(td)
			return nil, enum, err
		case td != nil && td.kind == "class" && !td.static:
			prop.Type = "Object"
			return td, nil, nil
		default:
			prop.Type = "Unsupported"
		}
	}
	return nil, nil, nil
}

func lastSegment(name string) string {
	return name[strings.LastIndexByte(name, '.')+1:]
}

func isList(typ string) bool {
	t := strings.TrimSuffix(typ, "?")
	if strings.HasSuffix(t, "[]") {
		return true
	}
	g := genRe.FindStringSubmatch(t)
	if g == nil {
		return false
	}
	switch lastSegment(g[1]) {
	case "List", "IList", "IEnumerable", "ICollection":
		return true
	}
	return false
}

func enumMembers(td *typeDef) ([]string, error) {
	var out []string
	for _, item := range strings.Split(td.src.masked[td.bodyStart+1:td.end], ",") {
		item = strings.TrimSpace(item)
		for strings.HasPrefix(item, "[") {
			end, err := match(item, 0)
			if err != nil {
				return nil, err
			}
			item = strings.TrimSpace(item[end+1:])
		}
		if name, _, _ := strings.Cut(item, "="); strings.TrimSpace(name) != "" {
			name = strings.TrimSpace(name)
			if !identRe.MatchString(name) {
				return nil, fmt.Errorf("enum %s: bad member %q", td.name, name)
			}
			out = append(out, name)
		}
	}
	return out, nil
}

// members returns the public read-write properties of td, its base classes'
// first, with defaults from initializers and the parameterless constructor.
// seen guards against an inheritance cycle.
func (p *parser) members(td *typeDef, seen []string) ([]member, error) {
	for _, s := range seen {
		if s == td.name {
			return nil, fmt.Errorf("class %s inherits from itself", td.name)
		}
	}
	var out []member
	if td.base != "" {
		base, err := p.lookup(td.base)
		if err != nil {
			return nil, err
		}
		if base != nil && base.kind == "class" {
			if out, err = p.members(base, append(seen, td.name)); err != nil {
				return nil, err
			}
		}
	}
	spans, err := splitMembers(td.src.masked, td.bodyStart+1, td.end)
	if err != nil {
		return nil, fmt.Errorf("class %s: %w", td.name, err)
	}
	var ctor [2]int
	for _, sp := range spans {
		m, isCtor, ok, err := parseMember(td, sp[0], sp[1])
		if err != nil {
			return nil, fmt.Errorf("class %s: %w", td.name, err)
		}
		switch {
		case isCtor:
			ctor = [2]int{sp[0], sp[1]}
		case ok:
			replaced := false
			for i := range out {
				if out[i].name == m.name {
					out[i], replaced = m, true
				}
			}
			if !replaced {
				out = append(out, m)
			}
		}
	}
	if ctor[1] > 0 {
		if err := applyConstructor(td.src, ctor, out); err != nil {
			return nil, fmt.Errorf("class %s constructor: %w", td.name, err)
		}
	}
	return out, nil
}

// splitMembers splits the class body between from and to into member
// declarations. A brace block ends a member unless an initializer follows it
// or it sits inside an expression.
func splitMembers(m string, from, to int) ([][2]int, error) {
	var out [][2]int
	for i := from; i < to; {
		for i < to && strings.ContainsRune(" \t\r\n", rune(m[i])) {
			i++
		}
		if i >= to {
			break
		}
		start, paren, assign := i, 0, false
	scan:
		for ; i < to; i++ {
			switch c := m[i]; {
			case c == '(' || c == '[':
				paren++
			case c == ')' || c == ']':
				paren--
			case c == '=' && paren == 0:
				assign = true
			case c == ';' && paren == 0:
				i++
				break scan
			case c == '{':
				end, err := match(m, i)
				if err != nil {
					return nil, err
				}
				i = end
				if paren == 0 && !assign {
					next := strings.TrimLeft(m[end+1:to], " \t\r\n")
					if !strings.HasPrefix(next, "=") || strings.HasPrefix(next, "=>") {
						i++
						break scan
					}
				}
			}
		}
		out = append(out, [2]int{start, i})
	}
	return out, nil
}

// parseMember reads the declaration between from and to. It reports a
// parameterless constructor through isCtor and a setting through ok.
func parseMember(td *typeDef, from, to int) (m member, isCtor, ok bool, err error) {
	s := td.src
	text := s.masked[from:to]
	var attrs [][2]int // attribute lists, relative to from, without brackets
	for {
		trimmed := strings.TrimLeft(text, " \t\r\n")
		if !strings.HasPrefix(trimmed, "[") {
			break
		}
		open := len(text) - len(trimmed)
		end, err := match(text, open)
		if err != nil {
			return m, false, false, err
		}
		attrs = append(attrs, [2]int{open + 1, end})
		text = strings.Repeat(" ", end+1) + text[end+1:]
	}
	brace := strings.IndexByte(text, '{')
	if brace < 0 || strings.ContainsAny(text[:brace], "=;") {
		return m, false, false, nil
	}
	head := strings.TrimSpace(text[:brace])
	if c := ctorRe.FindStringSubmatch(head); c != nil && c[1] == td.name {
		return m, true, false, nil
	}
	h := headRe.FindStringSubmatch(head)
	if h == nil {
		return m, false, false, nil
	}
	mods, typ, name := strings.Fields(h[1]), h[2], h[3]
	switch typ {
	case "class", "struct", "enum", "interface", "record":
		return m, false, false, nil
	}
	public := false
	for _, mod := range mods {
		switch mod {
		case "public":
			public = true
		case "static", "const":
			return m, false, false, nil
		}
	}
	end, err := match(text, brace)
	if err != nil {
		return m, false, false, err
	}
	acc := text[brace+1 : end]
	if !public || !getRe.MatchString(acc) || !setRe.MatchString(acc) || restrictedRe.MatchString(acc) {
		return m, false, false, nil
	}
	m = member{name: name, key: name, typ: strings.Join(strings.Fields(typ), "")}
	for _, a := range attrs {
		skip, key, err := readAttributes(s, from+a[0], from+a[1])
		if err != nil {
			return m, false, false, fmt.Errorf("property %s: %w", name, err)
		}
		if skip {
			return m, false, false, nil
		}
		if key != "" {
			m.key = key
		}
	}
	if !identRe.MatchString(m.key) {
		return m, false, false, fmt.Errorf("property %s: bad JSON key %q", name, m.key)
	}
	if tail := strings.TrimSpace(text[end+1:]); strings.HasPrefix(tail, "=") {
		eq := end + 1 + strings.IndexByte(text[end+1:], '=')
		semi := strings.LastIndexByte(text, ';')
		if semi < eq {
			semi = len(text)
		}
		m.def = parseDefault(s.code[from+eq+1:from+semi], isList(m.typ))
	}
	return m, false, true, nil
}

// readAttributes reads one attribute list. It reports whether the property is
// left out of JSON and the JSON key it sets.
func readAttributes(s *source, from, to int) (skip bool, key string, err error) {
	for _, part := range splitTop(s.masked, from, to, ',') {
		a := attrRe.FindStringSubmatchIndex(s.masked[part[0]:part[1]])
		if a == nil {
			return false, "", fmt.Errorf("unreadable attribute %q", strings.TrimSpace(s.code[part[0]:part[1]]))
		}
		name := strings.TrimSuffix(lastSegment(s.masked[part[0]+a[2]:part[0]+a[3]]), "Attribute")
		args := ""
		if a[4] >= 0 {
			args = strings.TrimSpace(s.code[part[0]+a[4] : part[0]+a[5]])
		}
		switch {
		case name == "JsonIgnore" || name == "XmlIgnore":
			if args != "" {
				return false, "", fmt.Errorf("[%s(%s)] is not supported", name, args)
			}
			skip = true
		case name == "JsonPropertyName":
			v, ok := csharpString(args)
			if !ok {
				return false, "", fmt.Errorf("[JsonPropertyName(%s)] needs a string literal", args)
			}
			key = v
		case name == "JsonConverter":
		case strings.HasPrefix(name, "Json") || strings.HasPrefix(name, "Xml"):
			return false, "", fmt.Errorf("attribute [%s] is not supported", name)
		}
	}
	return skip, key, nil
}

// splitTop splits masked text between from and to at sep outside brackets.
func splitTop(m string, from, to int, sep byte) [][2]int {
	var out [][2]int
	depth, start := 0, from
	for i := from; i < to; i++ {
		switch m[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, [2]int{start, i})
				start = i + 1
			}
		}
	}
	return append(out, [2]int{start, to})
}

// applyConstructor sets defaults from the top-level assignments in the
// constructor body. An assignment the generator cannot read clears the default.
func applyConstructor(s *source, span [2]int, members []member) error {
	open := span[0] + strings.IndexByte(s.masked[span[0]:span[1]], '{')
	end, err := match(s.masked, open)
	if err != nil {
		return err
	}
	for _, st := range splitTop(s.masked, open+1, end, ';') {
		a := assignRe.FindStringSubmatchIndex(s.masked[st[0]:st[1]])
		if a == nil {
			continue
		}
		name := s.masked[st[0]+a[2] : st[0]+a[3]]
		for i := range members {
			if members[i].name == name {
				members[i].def = parseDefault(s.code[st[0]+a[4]:st[1]], isList(members[i].typ))
			}
		}
	}
	return nil
}

// parseDefault returns C# expression expr as a JSON literal, or "" when it is
// not a plain literal. list says whether the property is a list type.
func parseDefault(expr string, list bool) string {
	e := strings.TrimSpace(expr)
	switch {
	case e == "true" || e == "false" || e == "null":
		return e
	case e == "string.Empty" || e == "String.Empty":
		return `""`
	case numRe.MatchString(e):
		return strings.TrimRight(strings.ReplaceAll(e, "_", ""), "LlUuFfDdMm")
	case emptyRe.MatchString(e):
		if list {
			return "[]"
		}
		return ""
	}
	v, ok := csharpString(e)
	if !ok {
		return ""
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// csharpString decodes a regular or verbatim C# string literal that makes up
// all of e.
func csharpString(e string) (string, bool) {
	if strings.HasPrefix(e, `@"`) && strings.HasSuffix(e, `"`) && len(e) >= 3 {
		body := e[2 : len(e)-1]
		if strings.Count(body, `"`)%2 != 0 || strings.Contains(strings.ReplaceAll(body, `""`, ""), `"`) {
			return "", false
		}
		return strings.ReplaceAll(body, `""`, `"`), true
	}
	if !strings.HasPrefix(e, `"`) || !strings.HasSuffix(e, `"`) || len(e) < 2 {
		return "", false
	}
	var b strings.Builder
	body := e[1 : len(e)-1]
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '"' {
			return "", false
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(body) {
			return "", false
		}
		switch body[i] {
		case '\'', '"', '\\':
			b.WriteByte(body[i])
		case '0':
			b.WriteByte(0)
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'u', 'U':
			n := 4
			if body[i] == 'U' {
				n = 8
			}
			if i+n >= len(body) {
				return "", false
			}
			// Go reads \u and \U escapes as C# does.
			r, _, _, err := strconv.UnquoteChar(body[i-1:i+1+n], '"')
			if err != nil {
				return "", false
			}
			b.WriteRune(r)
			i += n
		default:
			return "", false
		}
	}
	return b.String(), true
}
