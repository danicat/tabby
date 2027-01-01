// SPDX-License-Identifier: Apache-2.0

package a2ui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// positionalSchema maps each non-container catalog component to its ordered positional argument names.
// Children containers (Column, Row, Card, Grid, ActionBar) treat all positional arguments as child component IDs.
var positionalSchema = map[string][]string{
	// Layout & Disclosure (non-children)
	"Tabs":    {"tabs", "activeTabPath"},
	"Divider": {"label", "spacing"},
	"Callout": {"text", "tone", "title"},
	"Details": {"summary", "text", "open"},

	// Typography & Data Display
	"Heading":   {"text", "level"},
	"Text":      {"text", "variant"},
	"Badge":     {"label", "tone"},
	"List":      {"itemsPath", "title", "ordered"},
	"Table":     {"columns", "rowsPath", "title"},
	"KeyValue":  {"items", "title", "layout"},
	"Progress":  {"value", "label", "max", "tone"},
	"CodeBlock": {"code", "language", "title"},
	"Chart":     {"chartType", "dataPath", "title", "unit"},

	// Media
	"Image": {"src", "alt", "caption", "fit"},
	"Video": {"src", "alt", "poster", "title", "caption"},
	"Audio": {"src", "alt", "title", "caption"},

	// Forms & Decisions
	"TextField":    {"label", "valuePath", "placeholder", "inputType"},
	"TextArea":     {"label", "valuePath", "placeholder", "rows"},
	"Select":       {"label", "valuePath", "options", "placeholder"},
	"Checkbox":     {"label", "valuePath", "description"},
	"Switch":       {"label", "valuePath", "description"},
	"Slider":       {"label", "valuePath", "min", "max", "step", "unit"},
	"Button":       {"label", "actionName", "variant", "submit"},
	"DecisionCard": {"title", "selectionPath", "options", "prompt"},
	"CommentBox":   {"label", "valuePath", "placeholder", "submitLabel"},

	// Tabby-Native Primitive
	"TaskCard": {"cardId", "title", "status", "summary"},
}

// bindableValueProps lists component properties where an unquoted /pointer token
// compiles into an A2UI v1.0 {"path": "/..."} binding object.
var bindableValueProps = map[string]map[string]bool{
	"Card":      {"title": true, "subtitle": true, "badge": true},
	"Callout":   {"title": true, "text": true},
	"Details":   {"summary": true, "text": true},
	"Heading":   {"text": true},
	"Text":      {"text": true},
	"Badge":     {"label": true},
	"CodeBlock": {"code": true},
	"Progress":  {"value": true, "label": true},
	"Chart":     {"title": true, "subtitle": true},
	"Image":     {"src": true, "caption": true},
	"Video":     {"src": true},
	"Audio":     {"src": true},
	"TaskCard": {
		"cardId":         true,
		"title":          true,
		"status":         true,
		"summary":        true,
		"workspace":      true,
		"detailsSummary": true,
		"details":        true,
	},
}

// CompileExpress parses compact Express syntax into validated A2UI v1.0 wire messages.
func CompileExpress(def *Catalog, src string) ([]Message, error) {
	if def == nil {
		return nil, fmt.Errorf("catalog definition is nil")
	}

	var (
		surface    *CreateSurface
		components []map[string]any
		dataMsgs   []Message
	)

	lines := strings.Split(src, "\n")
	for idx, rawLine := range lines {
		lineNum := idx + 1
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		switch {
		case hasDirectivePrefix(line, "surface"):
			if surface != nil {
				return nil, fmt.Errorf("line %d: duplicate surface directive; only one surface per Express block is allowed", lineNum)
			}
			cs, err := parseSurfaceDirective(line)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			surface = cs

		case hasDirectivePrefix(line, "data"):
			if surface == nil {
				return nil, fmt.Errorf("line %d: surface directive must appear before data bindings", lineNum)
			}
			ud, err := parseDataDirective(surface.SurfaceID, line)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			dataMsgs = append(dataMsgs, Message{UpdateDataModel: ud})

		default:
			if surface == nil {
				return nil, fmt.Errorf("line %d: surface directive must appear before component definitions", lineNum)
			}
			comp, err := parseComponentLine(def, line)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			components = append(components, comp)
		}
	}

	if surface == nil {
		return nil, fmt.Errorf("line 1: missing surface directive; start with: surface <id> \"<title>\"")
	}
	if len(components) == 0 {
		return nil, fmt.Errorf("line %d: express block must define at least one component", len(lines))
	}

	msgs := make([]Message, 0, 2+len(dataMsgs))
	msgs = append(msgs, Message{CreateSurface: surface})
	msgs = append(msgs, Message{
		UpdateComponents: &UpdateComponents{
			SurfaceID:  surface.SurfaceID,
			Components: components,
		},
	})
	msgs = append(msgs, dataMsgs...)

	if err := ValidateMessages(def, msgs); err != nil {
		return nil, fmt.Errorf("compiled Express payload failed catalog validation: %w", err)
	}
	return msgs, nil
}

func hasDirectivePrefix(line, kw string) bool {
	if line == kw {
		return true
	}
	if !strings.HasPrefix(line, kw) {
		return false
	}
	next := line[len(kw)]
	return next == ' ' || next == '\t'
}

func parseSurfaceDirective(line string) (*CreateSurface, error) {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "surface"))
	if rest == "" {
		return nil, fmt.Errorf("surface directive requires an id, e.g. surface review-1 \"Release Review\"")
	}
	tokens, err := splitSpaceTokens(rest)
	if err != nil {
		return nil, err
	}
	if _, _, isKV := splitKeyValue(tokens[0]); isKV {
		return nil, fmt.Errorf("surface directive requires an id before options, got %q", tokens[0])
	}
	surfaceID, err := unquoteToken(tokens[0])
	if err != nil {
		return nil, fmt.Errorf("surface id: %w", err)
	}

	cs := &CreateSurface{
		SurfaceID: surfaceID,
		CatalogID: CatalogID,
		Mode:      "inline",
	}
	for _, tok := range tokens[1:] {
		if k, v, hasEq := splitKeyValue(tok); hasEq {
			switch k {
			case "mode":
				mode, err := unquoteToken(v)
				if err != nil {
					return nil, fmt.Errorf("surface mode: %w", err)
				}
				cs.Mode = mode
			case "lock", "lockOnSend":
				var b bool
				switch v {
				case "true":
					b = true
				case "false":
					b = false
				default:
					return nil, fmt.Errorf("surface %s: expected true or false, got %q", k, v)
				}
				cs.LockOnSend = &b
			case "title":
				title, err := unquoteToken(v)
				if err != nil {
					return nil, fmt.Errorf("surface title: %w", err)
				}
				cs.Title = title
			default:
				return nil, fmt.Errorf("unknown surface option %q (supported: title, mode, lock)", k)
			}
			continue
		}
		if cs.Title == "" {
			title, err := unquoteToken(tok)
			if err != nil {
				return nil, fmt.Errorf("surface title: %w", err)
			}
			cs.Title = title
		} else {
			return nil, fmt.Errorf("unexpected extra surface argument %q", tok)
		}
	}
	return cs, nil
}

func parseDataDirective(surfaceID, line string) (*UpdateDataModel, error) {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "data"))
	eq := strings.IndexByte(rest, '=')
	if eq < 0 {
		return nil, fmt.Errorf("data binding must use 'data /path = <json>', got %q", line)
	}
	ptr := strings.TrimSpace(rest[:eq])
	valRaw := strings.TrimSpace(rest[eq+1:])
	if ptr == "" || !strings.HasPrefix(ptr, "/") {
		return nil, fmt.Errorf("data binding path %q must be a JSON Pointer starting with '/'", ptr)
	}
	if valRaw == "" {
		return nil, fmt.Errorf("data binding for %q is missing a JSON value", ptr)
	}
	var val any
	if err := json.Unmarshal([]byte(valRaw), &val); err != nil {
		return nil, fmt.Errorf("invalid JSON value for %q: %w", ptr, err)
	}
	return &UpdateDataModel{
		SurfaceID: surfaceID,
		Path:      ptr,
		Value:     val,
	}, nil
}

func parseComponentLine(def *Catalog, line string) (map[string]any, error) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return nil, fmt.Errorf("expected '<id> = <Component>(...)', got %q", line)
	}
	id := strings.TrimSpace(line[:eq])
	if id == "" || strings.ContainsAny(id, " \t()") {
		return nil, fmt.Errorf("invalid component id %q", id)
	}

	call := strings.TrimSpace(line[eq+1:])
	openParen := strings.IndexByte(call, '(')
	if openParen <= 0 || !strings.HasSuffix(call, ")") {
		return nil, fmt.Errorf("component call must have form Component(args...), got %q", call)
	}
	kind := strings.TrimSpace(call[:openParen])
	if _, exists := def.Components[kind]; !exists {
		return nil, fmt.Errorf("unknown component %q (supported: %s)", kind, supportedComponentNames(def))
	}

	argsRaw := strings.TrimSpace(call[openParen+1 : len(call)-1])
	rawArgs, err := splitCommaArgs(argsRaw)
	if err != nil {
		return nil, err
	}

	comp := map[string]any{
		"id":        id,
		"component": kind,
	}

	var positional []string
	for _, arg := range rawArgs {
		if k, v, hasEq := splitKeyValue(arg); hasEq {
			if k == "id" || k == "component" {
				return nil, fmt.Errorf("cannot override reserved property %q via named argument", k)
			}
			if _, dup := comp[k]; dup {
				return nil, fmt.Errorf("duplicate named argument %q", k)
			}
			parsed, err := parseValueToken(kind, k, v)
			if err != nil {
				return nil, fmt.Errorf("argument %q: %w", k, err)
			}
			comp[k] = parsed
		} else {
			positional = append(positional, arg)
		}
	}

	if isChildrenContainer(kind) {
		if len(positional) > 0 {
			if _, hasNamed := comp["children"]; hasNamed {
				return nil, fmt.Errorf("%s children cannot be set both positionally and by name", kind)
			}
			children := make([]any, 0, len(positional))
			for _, p := range positional {
				childID, err := unquoteToken(p)
				if err != nil {
					return nil, fmt.Errorf("%s child id: %w", kind, err)
				}
				children = append(children, childID)
			}
			comp["children"] = children
		}
		return comp, nil
	}

	schema := positionalSchema[kind]
	if len(positional) > len(schema) {
		return nil, fmt.Errorf("%s accepts at most %d positional arguments (%s), got %d", kind, len(schema), strings.Join(schema, ", "), len(positional))
	}
	for i, raw := range positional {
		propName := resolvePositionalProp(kind, schema[i], raw)
		if _, alreadySet := comp[propName]; alreadySet {
			return nil, fmt.Errorf("%s property %q set both positionally and by name", kind, propName)
		}
		parsed, err := parseValueToken(kind, propName, raw)
		if err != nil {
			return nil, fmt.Errorf("%s positional argument %q: %w", kind, propName, err)
		}
		comp[propName] = parsed
	}
	return comp, nil
}

// resolvePositionalProp maps dual-source positional args (literal array vs /pointer) to the right property.
func resolvePositionalProp(kind, defaultProp, raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch {
	case kind == "List" && defaultProp == "itemsPath" && strings.HasPrefix(trimmed, "["):
		return "items"
	case kind == "Table" && defaultProp == "rowsPath" && strings.HasPrefix(trimmed, "["):
		return "rows"
	case kind == "KeyValue" && defaultProp == "items" && strings.HasPrefix(trimmed, "/"):
		return "itemsPath"
	case kind == "Chart" && defaultProp == "dataPath" && strings.HasPrefix(trimmed, "["):
		return "data"
	case kind == "Details" && defaultProp == "text" && strings.HasPrefix(trimmed, "["):
		return "children"
	default:
		return defaultProp
	}
}

func parseValueToken(kind, prop, raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("empty value")
	}

	// Bindable display properties turn unquoted /path into {"path": "/..."}.
	if props, ok := bindableValueProps[kind]; ok && props[prop] && strings.HasPrefix(raw, "/") {
		return map[string]any{"path": raw}, nil
	}

	// Quoted string, JSON object, or JSON array.
	switch raw[0] {
	case '"', '[', '{':
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, fmt.Errorf("invalid JSON literal %q: %w", raw, err)
		}
		return v, nil
	}

	if raw == "true" {
		return true, nil
	}
	if raw == "false" {
		return false, nil
	}
	if num, err := strconv.ParseFloat(raw, 64); err == nil {
		return num, nil
	}
	// Bare identifier or JSON Pointer path (e.g. sm, primary, /decision/selectedId).
	return raw, nil
}

func unquoteToken(tok string) (string, error) {
	tok = strings.TrimSpace(tok)
	if strings.HasPrefix(tok, "\"") {
		var s string
		if err := json.Unmarshal([]byte(tok), &s); err != nil {
			return "", fmt.Errorf("invalid quoted string %q: %w", tok, err)
		}
		return s, nil
	}
	return tok, nil
}

// splitKeyValue splits an unquoted `key=value` token, returning false if `=` appears
// only inside quotes, brackets, or braces (or not at all).
func splitKeyValue(tok string) (string, string, bool) {
	if tok == "" || tok[0] == '"' || tok[0] == '[' || tok[0] == '{' {
		return "", "", false
	}
	for i := 0; i < len(tok); i++ {
		switch tok[i] {
		case '=':
			if i == 0 {
				return "", "", false
			}
			return tok[:i], strings.TrimSpace(tok[i+1:]), true
		case ' ', '\t', '/', ':', '"', '\'', '[', ']', '{', '}':
			return "", "", false
		}
	}
	return "", "", false
}

// splitCommaArgs splits a component argument list on top-level commas, honoring
// quoted strings, backslash escapes, and nested [...] or {...} JSON literals.
func splitCommaArgs(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var (
		args    []string
		start   int
		inQuote bool
		escaped bool
		depth   int
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inQuote {
			switch c {
			case '\\':
				escaped = true
			case '"':
				inQuote = false
			}
			continue
		}
		switch c {
		case '"':
			inQuote = true
		case '[', '{':
			depth++
		case ']', '}', ')':
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("unexpected closing delimiter %q", string(c))
			}
		case ',':
			if depth == 0 {
				part := strings.TrimSpace(s[start:i])
				if part == "" {
					return nil, fmt.Errorf("empty argument before comma")
				}
				args = append(args, part)
				start = i + 1
			}
		}
	}
	if inQuote {
		return nil, fmt.Errorf("unterminated string literal")
	}
	if depth != 0 {
		return nil, fmt.Errorf("unbalanced brackets or braces in arguments")
	}
	last := strings.TrimSpace(s[start:])
	if last == "" {
		return nil, fmt.Errorf("trailing comma in arguments")
	}
	args = append(args, last)
	return args, nil
}

// splitSpaceTokens splits a surface directive into whitespace-separated tokens while
// keeping quoted strings (including key="quoted value") intact.
func splitSpaceTokens(s string) ([]string, error) {
	var (
		tokens  []string
		cur     strings.Builder
		inQuote bool
		escaped bool
	)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if inQuote {
			cur.WriteByte(c)
			switch c {
			case '\\':
				escaped = true
			case '"':
				inQuote = false
			}
			continue
		}
		if c == '"' {
			inQuote = true
			cur.WriteByte(c)
			continue
		}
		if c == ' ' || c == '\t' {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if inQuote {
		return nil, fmt.Errorf("unterminated string literal in surface directive")
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func supportedComponentNames(def *Catalog) string {
	names := make([]string, 0, len(def.Components))
	for name := range def.Components {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
