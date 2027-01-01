// SPDX-License-Identifier: Apache-2.0

package a2ui

import (
	"encoding/base64"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

var svgEventAttrPattern = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)

// ValidateMessages validates a sequence of A2UI v1.0 wire messages against the catalog.
func ValidateMessages(def *Catalog, msgs []Message) error {
	if def == nil {
		return fmt.Errorf("catalog definition is nil")
	}
	if len(msgs) == 0 {
		return fmt.Errorf("messages array must contain at least one A2UI v1.0 envelope")
	}
	for i, msg := range msgs {
		if err := ValidateMessage(def, msg); err != nil {
			return fmt.Errorf("messages[%d]: %w", i, err)
		}
	}
	return nil
}

// ValidateMessage validates a single A2UI v1.0 wire envelope against the catalog.
func ValidateMessage(def *Catalog, msg Message) error {
	count := 0
	if msg.CreateSurface != nil {
		count++
	}
	if msg.UpdateComponents != nil {
		count++
	}
	if msg.UpdateDataModel != nil {
		count++
	}
	if count != 1 {
		return fmt.Errorf("envelope must contain exactly one of createSurface, updateComponents, or updateDataModel (got %d)", count)
	}

	if msg.CreateSurface != nil {
		return validateCreateSurface(def, msg.CreateSurface)
	}
	if msg.UpdateComponents != nil {
		return validateUpdateComponents(def, msg.UpdateComponents)
	}
	return validateUpdateDataModel(msg.UpdateDataModel)
}

// BuildSurface validates and applies an ordered sequence of A2UI v1.0 envelopes
// into a single inline Surface ready for rendering.
func BuildSurface(def *Catalog, msgs []Message) (*Surface, error) {
	if err := ValidateMessages(def, msgs); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	surfaces := make(map[string]*Surface)
	var active *Surface

	for _, msg := range msgs {
		switch {
		case msg.CreateSurface != nil:
			cs := msg.CreateSurface
			lockOnSend := true
			if cs.LockOnSend != nil {
				lockOnSend = *cs.LockOnSend
			}
			title := strings.TrimSpace(cs.Title)
			if title == "" {
				title = cs.SurfaceID
			}
			catalogID := cs.CatalogID
			if catalogID == "" {
				catalogID = def.CatalogID
			}
			surf := &Surface{
				SurfaceID:  cs.SurfaceID,
				CatalogID:  catalogID,
				Title:      title,
				Mode:       "inline",
				LockOnSend: lockOnSend,
				Components: []map[string]any{},
				DataModel:  map[string]any{},
				UpdatedAt:  now,
			}
			surfaces[cs.SurfaceID] = surf
			active = surf

		case msg.UpdateComponents != nil:
			uc := msg.UpdateComponents
			surf, ok := surfaces[uc.SurfaceID]
			if !ok {
				return nil, fmt.Errorf("surface %q does not exist; send createSurface first", uc.SurfaceID)
			}
			surf.Components = CloneComponents(uc.Components)
			surf.UpdatedAt = now
			active = surf

		case msg.UpdateDataModel != nil:
			ud := msg.UpdateDataModel
			surf, ok := surfaces[ud.SurfaceID]
			if !ok {
				return nil, fmt.Errorf("surface %q does not exist; send createSurface first", ud.SurfaceID)
			}
			nextModel, err := SetPointer(surf.DataModel, ud.Path, ud.Value)
			if err != nil {
				return nil, err
			}
			surf.DataModel = nextModel
			surf.UpdatedAt = now
			active = surf
		}
	}

	if active == nil {
		return nil, fmt.Errorf("messages must create a surface with createSurface")
	}
	if len(active.Components) == 0 {
		return nil, fmt.Errorf("surface %q has no components; include an updateComponents envelope", active.SurfaceID)
	}
	return CloneSurface(active), nil
}

func validateCreateSurface(def *Catalog, cs *CreateSurface) error {
	if strings.TrimSpace(cs.SurfaceID) == "" {
		return fmt.Errorf("createSurface.surfaceId is required")
	}
	if cs.CatalogID != "" && cs.CatalogID != def.CatalogID {
		return fmt.Errorf("createSurface.catalogId %q does not match supported catalog %q", cs.CatalogID, def.CatalogID)
	}
	if cs.Mode != "" && cs.Mode != "inline" {
		return fmt.Errorf("createSurface.mode %q must be \"inline\" for tabby_canvas", cs.Mode)
	}
	return nil
}

func isChildrenContainer(kind string) bool {
	switch kind {
	case "Column", "Row", "Card", "Grid", "ActionBar":
		return true
	default:
		return false
	}
}

func validateUpdateComponents(def *Catalog, uc *UpdateComponents) error {
	if strings.TrimSpace(uc.SurfaceID) == "" {
		return fmt.Errorf("updateComponents.surfaceId is required")
	}
	if len(uc.Components) == 0 {
		return fmt.Errorf("updateComponents.components must not be empty")
	}

	seen := make(map[string]struct{}, len(uc.Components))
	for i, comp := range uc.Components {
		id, ok := comp["id"].(string)
		if !ok || strings.TrimSpace(id) == "" {
			return fmt.Errorf("components[%d].id must be a non-empty string", i)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("components[%d].id %q is duplicated", i, id)
		}
		seen[id] = struct{}{}

		kind, ok := comp["component"].(string)
		if !ok || strings.TrimSpace(kind) == "" {
			return fmt.Errorf("components[%d] (%q): component type is required", i, id)
		}
		spec, exists := def.Components[kind]
		if !exists {
			return fmt.Errorf("components[%d] (%q): unknown component %q in catalog %q", i, id, kind, def.CatalogID)
		}
		if err := validateComponentAgainstSpec(kind, spec, comp); err != nil {
			return fmt.Errorf("components[%d] (%q, %s): %w", i, id, kind, err)
		}
	}

	childrenOf := make(map[string][]string, len(uc.Components))
	for _, comp := range uc.Components {
		kind, _ := comp["component"].(string)
		id, _ := comp["id"].(string)

		if isChildrenContainer(kind) {
			children, ok := toStringSlice(comp["children"])
			if !ok {
				return fmt.Errorf("component %q (%s): children must be an array of non-empty component IDs", id, kind)
			}
			for _, childID := range children {
				if _, exists := seen[childID]; !exists {
					return fmt.Errorf("component %q (%s): child %q not found in components", id, kind, childID)
				}
			}
			childrenOf[id] = append(childrenOf[id], children...)
		}

		if kind == "Details" {
			if rawChildren, ok := comp["children"]; ok && rawChildren != nil {
				children, ok := toStringSlice(rawChildren)
				if !ok || len(children) == 0 {
					return fmt.Errorf("component %q (Details): children must be a non-empty array of component IDs", id)
				}
				for _, childID := range children {
					if _, exists := seen[childID]; !exists {
						return fmt.Errorf("component %q (Details): child %q not found in components", id, childID)
					}
				}
				childrenOf[id] = append(childrenOf[id], children...)
			}
		}

		if kind == "Tabs" {
			tabs, _ := comp["tabs"].([]any)
			for ti, rawTab := range tabs {
				tab, _ := rawTab.(map[string]any)
				children, _ := toStringSlice(tab["children"])
				for _, childID := range children {
					if _, exists := seen[childID]; !exists {
						return fmt.Errorf("component %q (Tabs): tabs[%d] child %q not found in components", id, ti, childID)
					}
				}
				childrenOf[id] = append(childrenOf[id], children...)
			}
		}
	}

	return detectComponentCycles(uc.Components, childrenOf)
}

func detectComponentCycles(comps []map[string]any, childrenOf map[string][]string) error {
	state := make(map[string]uint8, len(comps))
	var visit func(id string) error
	visit = func(id string) error {
		state[id] = 1
		for _, childID := range childrenOf[id] {
			switch state[childID] {
			case 1:
				return fmt.Errorf("component cycle detected: %q references ancestor %q", id, childID)
			case 0:
				if err := visit(childID); err != nil {
					return err
				}
			}
		}
		state[id] = 2
		return nil
	}

	for _, comp := range comps {
		id, _ := comp["id"].(string)
		if state[id] == 0 {
			if err := visit(id); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateComponentAgainstSpec(kind string, spec ComponentSpec, comp map[string]any) error {
	for _, req := range spec.Required {
		val, exists := comp[req]
		if !exists || val == nil {
			return fmt.Errorf("missing required property %q", req)
		}
	}

	for key, val := range comp {
		propSpec, known := spec.Properties[key]
		if !known {
			return fmt.Errorf("unknown property %q", key)
		}
		if err := validatePropertySpec(key, propSpec, val); err != nil {
			return err
		}
	}

	switch kind {
	case "Column", "Row", "Card", "Grid", "ActionBar":
		if _, ok := toStringSlice(comp["children"]); !ok {
			return fmt.Errorf("children must be an array of non-empty strings")
		}
		if kind == "Card" {
			for _, prop := range []string{"title", "subtitle", "badge"} {
				if v, ok := comp[prop]; ok && v != nil {
					if err := validateBindableString(prop, v); err != nil {
						return err
					}
				}
			}
		}
	case "Tabs":
		if err := validateTabsSpec(comp["tabs"]); err != nil {
			return err
		}
	case "Callout":
		if err := validateBindableString("text", comp["text"]); err != nil {
			return err
		}
		if v, ok := comp["title"]; ok && v != nil {
			if err := validateBindableString("title", v); err != nil {
				return err
			}
		}
	case "Details":
		if err := validateDetailsSpec(comp); err != nil {
			return err
		}
	case "Text", "Heading":
		if err := validateBindableString("text", comp["text"]); err != nil {
			return err
		}
	case "Badge":
		if err := validateBindableString("label", comp["label"]); err != nil {
			return err
		}
	case "CodeBlock":
		if err := validateBindableString("code", comp["code"]); err != nil {
			return err
		}
	case "List":
		if err := validateListSource(comp); err != nil {
			return err
		}
	case "Table":
		if err := validateTableSpec(comp); err != nil {
			return err
		}
	case "KeyValue":
		if err := validateKeyValueSpec(comp); err != nil {
			return err
		}
	case "Progress":
		if err := validateProgressSpec(comp); err != nil {
			return err
		}
	case "Chart":
		if err := validateChartSpec(comp); err != nil {
			return err
		}
	case "Image", "Audio", "Video":
		if err := validateMediaSource("src", comp["src"]); err != nil {
			return err
		}
		if kind == "Image" {
			if v, ok := comp["caption"]; ok && v != nil {
				if err := validateBindableString("caption", v); err != nil {
					return err
				}
			}
		}
		if kind == "Video" {
			if poster, ok := comp["poster"].(string); ok && poster != "" && !IsSafeMediaURI(poster) {
				return fmt.Errorf("poster must be a safe data:, blob:, or loopback URI")
			}
		}
	case "Select":
		if err := validateSelectOptions(comp["options"]); err != nil {
			return err
		}
	case "Slider":
		minVal, _ := toFloat64(comp["min"])
		maxVal, _ := toFloat64(comp["max"])
		if maxVal <= minVal {
			return fmt.Errorf("max (%v) must be greater than min (%v)", maxVal, minVal)
		}
		if rawStep, ok := comp["step"]; ok && rawStep != nil {
			stepVal, _ := toFloat64(rawStep)
			if stepVal <= 0 {
				return fmt.Errorf("step must be positive (got %v)", stepVal)
			}
		}
	case "DecisionCard":
		if err := validateDecisionOptions(comp["options"]); err != nil {
			return err
		}
	case "TaskCard":
		if err := validateTaskCardSpec(comp); err != nil {
			return err
		}
	}
	return nil
}

func validateDetailsSpec(comp map[string]any) error {
	if err := validateBindableString("summary", comp["summary"]); err != nil {
		return err
	}
	_, hasText := comp["text"]
	_, hasChildren := comp["children"]
	if !hasText && !hasChildren {
		return fmt.Errorf("details requires either \"text\" or \"children\"")
	}
	if hasText {
		if err := validateBindableString("text", comp["text"]); err != nil {
			return err
		}
	}
	if hasChildren {
		if children, ok := toStringSlice(comp["children"]); !ok || len(children) == 0 {
			return fmt.Errorf("children must be a non-empty array of component IDs")
		}
	}
	return nil
}

func validateTaskCardSpec(comp map[string]any) error {
	for _, prop := range []string{"cardId", "title", "status", "summary", "workspace", "detailsSummary", "details"} {
		if v, ok := comp[prop]; ok && v != nil {
			if err := validateBindableString(prop, v); err != nil {
				return err
			}
		}
	}
	if rawTags, ok := comp["tags"]; ok && rawTags != nil {
		if _, ok := toStringSliceAllowEmpty(rawTags); !ok {
			return fmt.Errorf("tags must be an array of strings")
		}
	}
	if rawReasons, ok := comp["reasons"]; ok && rawReasons != nil {
		if _, ok := toStringSliceAllowEmpty(rawReasons); !ok {
			return fmt.Errorf("reasons must be an array of strings")
		}
	}
	if rawBadges, ok := comp["badges"]; ok && rawBadges != nil {
		items, ok := rawBadges.([]any)
		if !ok {
			return fmt.Errorf("badges must be an array of strings or {label, tone} objects")
		}
		for i, item := range items {
			switch v := item.(type) {
			case string:
				if strings.TrimSpace(v) == "" {
					return fmt.Errorf("badges[%d] string must not be empty", i)
				}
			case map[string]any:
				lbl, _ := v["label"].(string)
				if strings.TrimSpace(lbl) == "" {
					return fmt.Errorf("badges[%d] object requires a non-empty label", i)
				}
				if tone, ok := v["tone"].(string); ok && tone != "" {
					if !slices.Contains([]string{"default", "info", "success", "warning", "danger"}, tone) {
						return fmt.Errorf("badges[%d].tone %q must be default, info, success, warning, or danger", i, tone)
					}
				}
			default:
				return fmt.Errorf("badges[%d] must be a string or {label, tone} object", i)
			}
		}
	}
	return nil
}

func validatePropertySpec(key string, spec PropertySpec, val any) error {
	if spec.Type != nil {
		if err := checkJSONType(key, spec.Type, val); err != nil {
			return err
		}
	}
	if spec.Const != "" {
		s, ok := val.(string)
		if !ok || s != spec.Const {
			return fmt.Errorf("property %q must equal %q", key, spec.Const)
		}
	}
	if len(spec.Enum) > 0 {
		s, ok := val.(string)
		if !ok || !slices.Contains(spec.Enum, s) {
			return fmt.Errorf("property %q must be one of [%s]", key, strings.Join(spec.Enum, ", "))
		}
	}
	if spec.Pattern == "^/" {
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("property %q must be a JSON Pointer starting with '/'", key)
		}
		if err := validateJSONPointer(s, false); err != nil {
			return fmt.Errorf("property %q: %w", key, err)
		}
	}
	if spec.MinLength > 0 {
		s, ok := val.(string)
		if !ok || len(strings.TrimSpace(s)) < spec.MinLength {
			return fmt.Errorf("property %q must be a string with length >= %d", key, spec.MinLength)
		}
	}
	if spec.MinItems > 0 {
		n, ok := sliceLen(val)
		if !ok || n < spec.MinItems {
			return fmt.Errorf("property %q must be an array with at least %d items", key, spec.MinItems)
		}
	}
	if spec.Minimum != nil {
		num, ok := toFloat64(val)
		if ok && num < *spec.Minimum {
			return fmt.Errorf("property %q must be >= %v", key, *spec.Minimum)
		}
	}
	if spec.Maximum != nil {
		num, ok := toFloat64(val)
		if ok && num > *spec.Maximum {
			return fmt.Errorf("property %q must be <= %v", key, *spec.Maximum)
		}
	}
	return nil
}

func checkJSONType(key string, expected any, val any) error {
	allowed := allowedTypes(expected)
	if len(allowed) == 0 {
		return nil
	}
	actual := actualJSONType(val)
	if slices.Contains(allowed, actual) {
		return nil
	}
	return fmt.Errorf("property %q has type %s, want %s", key, actual, strings.Join(allowed, " or "))
}

func allowedTypes(raw any) []string {
	switch t := raw.(type) {
	case string:
		return []string{t}
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func actualJSONType(val any) string {
	switch val.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	case []any, []string:
		return "array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	default:
		return fmt.Sprintf("%T", val)
	}
}

func toFloat64(val any) (float64, bool) {
	switch n := val.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func sliceLen(val any) (int, bool) {
	switch s := val.(type) {
	case []any:
		return len(s), true
	case []string:
		return len(s), true
	default:
		return 0, false
	}
}

func validateBindableString(prop string, val any) error {
	switch v := val.(type) {
	case string:
		return nil
	case map[string]any:
		p, ok := v["path"].(string)
		if !ok {
			return fmt.Errorf("%s binding object must contain a JSON Pointer 'path' starting with '/'", prop)
		}
		if err := validateJSONPointer(p, false); err != nil {
			return fmt.Errorf("%s binding object: %w", prop, err)
		}
		return nil
	default:
		return fmt.Errorf("%s must be a string or {\"path\": \"/...\"} binding", prop)
	}
}

func validateMediaSource(prop string, val any) error {
	switch v := val.(type) {
	case string:
		if !IsSafeMediaURI(v) {
			return fmt.Errorf("%s must be a safe data:, blob:, or loopback URI (SVG payloads must not contain scripts or event handlers)", prop)
		}
		return nil
	case map[string]any:
		p, ok := v["path"].(string)
		if !ok {
			return fmt.Errorf("%s binding object must contain a JSON Pointer 'path' starting with '/'", prop)
		}
		if err := validateJSONPointer(p, false); err != nil {
			return fmt.Errorf("%s binding object: %w", prop, err)
		}
		return nil
	default:
		return fmt.Errorf("%s must be a safe URI string or {\"path\": \"/...\"} binding", prop)
	}
}

func validateTabsSpec(raw any) error {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return fmt.Errorf("tabs must be a non-empty array of tab objects")
	}
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		tab, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("tabs[%d] must be an object", i)
		}
		id, _ := tab["id"].(string)
		label, _ := tab["label"].(string)
		if strings.TrimSpace(id) == "" || strings.TrimSpace(label) == "" {
			return fmt.Errorf("tabs[%d] requires non-empty id and label", i)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("tabs[%d].id %q is duplicated", i, id)
		}
		seen[id] = struct{}{}
		children, ok := toStringSlice(tab["children"])
		if !ok || len(children) == 0 {
			return fmt.Errorf("tabs[%d].children must be a non-empty array of component IDs", i)
		}
	}
	return nil
}

func validateListSource(comp map[string]any) error {
	_, hasItems := comp["items"]
	_, hasPath := comp["itemsPath"]
	if !hasItems && !hasPath {
		return fmt.Errorf("list requires either \"items\" or \"itemsPath\"")
	}
	if hasItems {
		items, ok := comp["items"].([]any)
		if !ok {
			return fmt.Errorf("items must be an array")
		}
		for i, item := range items {
			switch v := item.(type) {
			case string:
				continue
			case map[string]any:
				if t, ok := v["title"].(string); !ok || strings.TrimSpace(t) == "" {
					return fmt.Errorf("items[%d] object requires a non-empty title", i)
				}
			default:
				return fmt.Errorf("items[%d] must be a string or object with title", i)
			}
		}
	}
	return nil
}

func validateTableSpec(comp map[string]any) error {
	cols, ok := comp["columns"].([]any)
	if !ok || len(cols) == 0 {
		return fmt.Errorf("columns must be a non-empty array")
	}
	for i, rawCol := range cols {
		col, ok := rawCol.(map[string]any)
		if !ok {
			return fmt.Errorf("columns[%d] must be an object with key and label", i)
		}
		key, _ := col["key"].(string)
		label, _ := col["label"].(string)
		if strings.TrimSpace(key) == "" || strings.TrimSpace(label) == "" {
			return fmt.Errorf("columns[%d] requires non-empty key and label", i)
		}
		if align, ok := col["align"].(string); ok && align != "" {
			if align != "left" && align != "center" && align != "right" {
				return fmt.Errorf("columns[%d].align must be left, center, or right", i)
			}
		}
	}
	_, hasRows := comp["rows"]
	_, hasPath := comp["rowsPath"]
	if !hasRows && !hasPath {
		return fmt.Errorf("table requires either \"rows\" or \"rowsPath\"")
	}
	if hasRows {
		rows, ok := comp["rows"].([]any)
		if !ok {
			return fmt.Errorf("rows must be an array of row objects")
		}
		for i, rawRow := range rows {
			if _, ok := rawRow.(map[string]any); !ok {
				return fmt.Errorf("rows[%d] must be an object", i)
			}
		}
	}
	return nil
}

func validateKeyValueSpec(comp map[string]any) error {
	_, hasItems := comp["items"]
	_, hasPath := comp["itemsPath"]
	if !hasItems && !hasPath {
		return fmt.Errorf("keyValue requires either \"items\" or \"itemsPath\"")
	}
	if hasItems {
		items, ok := comp["items"].([]any)
		if !ok {
			return fmt.Errorf("items must be an array of {key, value} objects")
		}
		for i, raw := range items {
			m, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("items[%d] must be an object with key and value", i)
			}
			k, _ := m["key"].(string)
			if strings.TrimSpace(k) == "" {
				return fmt.Errorf("items[%d].key must be a non-empty string", i)
			}
			if _, exists := m["value"]; !exists {
				return fmt.Errorf("items[%d].value is required", i)
			}
			if err := validateBindableString("value", m["value"]); err != nil {
				return fmt.Errorf("items[%d]: %w", i, err)
			}
		}
	}
	return nil
}

func validateProgressSpec(comp map[string]any) error {
	if v, ok := comp["label"]; ok && v != nil {
		if err := validateBindableString("label", v); err != nil {
			return err
		}
	}
	rawVal, hasVal := comp["value"]
	_, hasPath := comp["valuePath"]
	if !hasVal && !hasPath {
		return fmt.Errorf("progress requires either \"value\" or \"valuePath\"")
	}
	if hasVal {
		switch v := rawVal.(type) {
		case float64, int, int64:
			num, _ := toFloat64(v)
			if num < 0 {
				return fmt.Errorf("value must be >= 0 (got %v)", num)
			}
		case map[string]any:
			p, ok := v["path"].(string)
			if !ok {
				return fmt.Errorf("value binding object must contain a JSON Pointer 'path' starting with '/'")
			}
			if err := validateJSONPointer(p, false); err != nil {
				return fmt.Errorf("value binding object: %w", err)
			}
		default:
			return fmt.Errorf("value must be a number or {\"path\": \"/...\"} binding")
		}
	}
	return nil
}

func validateChartSpec(comp map[string]any) error {
	for _, prop := range []string{"title", "subtitle"} {
		if v, ok := comp[prop]; ok && v != nil {
			if err := validateBindableString(prop, v); err != nil {
				return err
			}
		}
	}

	_, hasData := comp["data"]
	_, hasDataPath := comp["dataPath"]
	_, hasSeries := comp["series"]
	sources := 0
	if hasData {
		sources++
	}
	if hasDataPath {
		sources++
	}
	if hasSeries {
		sources++
	}
	if sources == 0 {
		return fmt.Errorf("chart requires one of \"data\", \"series\", or \"dataPath\"")
	}
	if sources > 1 {
		return fmt.Errorf("chart accepts only one of \"data\", \"series\", or \"dataPath\"")
	}

	chartType, _ := comp["chartType"].(string)

	if hasData {
		pts, ok := comp["data"].([]any)
		if !ok || len(pts) == 0 {
			return fmt.Errorf("data must be a non-empty array of {label, value} points")
		}
		var sum float64
		for i, rawPt := range pts {
			val, err := validateChartPoint(rawPt, fmt.Sprintf("data[%d]", i))
			if err != nil {
				return err
			}
			if chartType == "pie" || chartType == "donut" {
				if val < 0 {
					return fmt.Errorf("data[%d].value must be >= 0 for %s charts (got %v)", i, chartType, val)
				}
				sum += val
			}
		}
		if (chartType == "pie" || chartType == "donut") && sum <= 0 {
			return fmt.Errorf("%s chart requires at least one positive value (sum is %v)", chartType, sum)
		}
	}

	if hasSeries {
		if chartType == "pie" || chartType == "donut" {
			return fmt.Errorf("%s chart requires \"data\" or \"dataPath\" of {label, value} slices, not \"series\"", chartType)
		}
		seriesList, ok := comp["series"].([]any)
		if !ok || len(seriesList) == 0 {
			return fmt.Errorf("series must be a non-empty array of {name, points} objects")
		}
		for i, rawSeries := range seriesList {
			sm, ok := rawSeries.(map[string]any)
			if !ok {
				return fmt.Errorf("series[%d] must be an object with name and points", i)
			}
			name, _ := sm["name"].(string)
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("series[%d].name must be a non-empty string", i)
			}
			pts, ok := sm["points"].([]any)
			if !ok || len(pts) == 0 {
				return fmt.Errorf("series[%d].points must be a non-empty array of {label, value} points", i)
			}
			for j, rawPt := range pts {
				if _, err := validateChartPoint(rawPt, fmt.Sprintf("series[%d].points[%d]", i, j)); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func validateChartPoint(raw any, prefix string) (float64, error) {
	pt, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("%s must be an object with label and value", prefix)
	}
	label, _ := pt["label"].(string)
	if strings.TrimSpace(label) == "" {
		return 0, fmt.Errorf("%s.label must be a non-empty string", prefix)
	}
	val, ok := toFloat64(pt["value"])
	if !ok || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("%s.value must be a finite number", prefix)
	}
	return val, nil
}

func validateSelectOptions(raw any) error {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return fmt.Errorf("options must be a non-empty array")
	}
	for i, item := range items {
		switch v := item.(type) {
		case string:
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("options[%d] string must not be empty", i)
			}
		case map[string]any:
			valStr, _ := v["value"].(string)
			lblStr, _ := v["label"].(string)
			if strings.TrimSpace(valStr) == "" || strings.TrimSpace(lblStr) == "" {
				return fmt.Errorf("options[%d] object requires non-empty value and label", i)
			}
		default:
			return fmt.Errorf("options[%d] must be a string or {value, label} object", i)
		}
	}
	return nil
}

func validateDecisionOptions(raw any) error {
	items, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("options must be an array of at least 2 decision options")
	}
	if len(items) < 2 {
		return fmt.Errorf("options must contain at least 2 choices (got %d)", len(items))
	}
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		opt, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("options[%d] must be an object", i)
		}
		id, _ := opt["id"].(string)
		label, _ := opt["label"].(string)
		summary, _ := opt["summary"].(string)
		if strings.TrimSpace(id) == "" || strings.TrimSpace(label) == "" || strings.TrimSpace(summary) == "" {
			return fmt.Errorf("options[%d] requires non-empty id, label, and summary", i)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("options[%d].id %q is duplicated", i, id)
		}
		seen[id] = struct{}{}
		if _, ok := toStringSliceAllowEmpty(opt["pros"]); !ok {
			return fmt.Errorf("options[%d].pros must be an array of strings", i)
		}
		if _, ok := toStringSliceAllowEmpty(opt["cons"]); !ok {
			return fmt.Errorf("options[%d].cons must be an array of strings", i)
		}
	}
	return nil
}

func validateUpdateDataModel(ud *UpdateDataModel) error {
	if strings.TrimSpace(ud.SurfaceID) == "" {
		return fmt.Errorf("updateDataModel.surfaceId is required")
	}
	if err := validateJSONPointer(ud.Path, true); err != nil {
		return fmt.Errorf("updateDataModel.path %q: %w", ud.Path, err)
	}
	if err := validateSafeDataValue(ud.Value); err != nil {
		return fmt.Errorf("updateDataModel.value: %w", err)
	}
	return nil
}

func isForbiddenPointerSegment(seg string) bool {
	switch seg {
	case "__proto__", "prototype", "constructor":
		return true
	default:
		return false
	}
}

func validateJSONPointer(ptr string, allowEmpty bool) error {
	if ptr == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("must be a JSON Pointer starting with '/'")
	}
	if !strings.HasPrefix(ptr, "/") {
		return fmt.Errorf("must be a JSON Pointer starting with '/'")
	}
	if ptr == "/" {
		return nil
	}
	for _, rawSeg := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
		seg := unescapePointer(rawSeg)
		if isForbiddenPointerSegment(seg) {
			return fmt.Errorf("forbidden prototype segment %q in JSON Pointer %q", seg, ptr)
		}
	}
	return nil
}

func validateSafeDataValue(v any) error {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if isForbiddenPointerSegment(k) {
				return fmt.Errorf("forbidden prototype key %q in data model", k)
			}
			if err := validateSafeDataValue(val); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range t {
			if err := validateSafeDataValue(item); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsSafeMediaURI enforces strict safe-URL validation: data:, blob:, or loopback HTTP only,
// and rejects active SVG constructs (<script>, event handlers, foreignObject, javascript:).
func IsSafeMediaURI(uri string) bool {
	trimmed := strings.TrimSpace(uri)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "data:image/svg+xml") {
		return isSafeSVGDataURI(trimmed)
	}
	if strings.HasPrefix(lower, "data:image/") ||
		strings.HasPrefix(lower, "data:video/") ||
		strings.HasPrefix(lower, "data:audio/") ||
		strings.HasPrefix(lower, "blob:") {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil || strings.ToLower(u.Scheme) != "http" || u.User != nil || u.Opaque != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func isSafeSVGDataURI(uri string) bool {
	comma := strings.IndexByte(uri, ',')
	if comma < 0 {
		return false
	}
	header := strings.ToLower(uri[:comma])
	body := uri[comma+1:]

	var decoded string
	if strings.Contains(header, ";base64") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
		if err != nil {
			return false
		}
		decoded = string(raw)
	} else {
		u, err := url.PathUnescape(body)
		if err != nil {
			decoded = body
		} else {
			decoded = u
		}
	}

	lower := strings.ToLower(decoded)
	if !strings.Contains(lower, "<svg") {
		return false
	}
	for _, forbidden := range []string{"<script", "</script", "<foreignobject", "javascript:", "vbscript:"} {
		if strings.Contains(lower, forbidden) {
			return false
		}
	}
	return !svgEventAttrPattern.MatchString(decoded)
}

func toStringSlice(raw any) ([]string, bool) {
	items, ok := raw.([]any)
	if !ok {
		if ss, ok := raw.([]string); ok {
			for _, s := range ss {
				if strings.TrimSpace(s) == "" {
					return nil, false
				}
			}
			return ss, true
		}
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		s, ok := it.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func toStringSliceAllowEmpty(raw any) ([]string, bool) {
	items, ok := raw.([]any)
	if !ok {
		if ss, ok := raw.([]string); ok {
			return ss, true
		}
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// SetPointer applies value to model at the given JSON Pointer path.
func SetPointer(model map[string]any, pointer string, value any) (map[string]any, error) {
	if model == nil {
		model = make(map[string]any)
	}
	if err := validateJSONPointer(pointer, true); err != nil {
		return nil, err
	}
	if err := validateSafeDataValue(value); err != nil {
		return nil, err
	}
	if pointer == "" || pointer == "/" {
		m, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("root updateDataModel value must be a JSON object")
		}
		return CloneMap(m), nil
	}

	parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	cur := model
	for i := 0; i < len(parts)-1; i++ {
		seg := unescapePointer(parts[i])
		next, ok := cur[seg].(map[string]any)
		if !ok {
			next = make(map[string]any)
			cur[seg] = next
		}
		cur = next
	}
	cur[unescapePointer(parts[len(parts)-1])] = CloneAny(value)
	return model, nil
}

// GetPointer resolves a JSON Pointer path against model.
func GetPointer(model map[string]any, pointer string) (any, bool) {
	if err := validateJSONPointer(pointer, true); err != nil {
		return nil, false
	}
	if pointer == "" || pointer == "/" {
		return model, true
	}
	parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	var cur any = model
	for _, rawSeg := range parts {
		seg := unescapePointer(rawSeg)
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		val, exists := m[seg]
		if !exists {
			return nil, false
		}
		cur = val
	}
	return cur, true
}

func resolveBindableString(model map[string]any, val any) string {
	switch v := val.(type) {
	case string:
		return v
	case map[string]any:
		if p, ok := v["path"].(string); ok {
			if resolved, exists := GetPointer(model, p); exists && resolved != nil {
				return fmt.Sprintf("%v", resolved)
			}
		}
	}
	return ""
}

func unescapePointer(s string) string {
	s = strings.ReplaceAll(s, "~1", "/")
	return strings.ReplaceAll(s, "~0", "~")
}

// CloneMap returns a deep copy of a JSON-compatible map.
func CloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = CloneAny(v)
	}
	return out
}

// CloneAny returns a deep copy of a JSON-compatible value.
func CloneAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return CloneMap(t)
	case []any:
		cp := make([]any, len(t))
		for i, it := range t {
			cp[i] = CloneAny(it)
		}
		return cp
	default:
		return t
	}
}

// CloneComponents returns a deep copy of a component slice.
func CloneComponents(in []map[string]any) []map[string]any {
	out := make([]map[string]any, len(in))
	for i, c := range in {
		out[i] = CloneMap(c)
	}
	return out
}

// CloneSurface returns a deep copy of a Surface.
func CloneSurface(s *Surface) *Surface {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Components = CloneComponents(s.Components)
	cp.DataModel = CloneMap(s.DataModel)
	return &cp
}

// FormatPlainText renders a human-readable plain-text summary of a Surface for non-UI clients.
func FormatPlainText(s *Surface) string {
	if s == nil {
		return "No active canvas surface."
	}
	var b strings.Builder
	title := s.Title
	if title == "" {
		title = s.SurfaceID
	}
	fmt.Fprintf(&b, "Tabby Canvas: %s (%s)\n", title, s.SurfaceID)

	for _, comp := range s.Components {
		kind, _ := comp["component"].(string)
		switch kind {
		case "Heading":
			fmt.Fprintf(&b, "\n[Heading] %s\n", resolveBindableString(s.DataModel, comp["text"]))
		case "Text":
			fmt.Fprintf(&b, "\n[Text] %s\n", resolveBindableString(s.DataModel, comp["text"]))
		case "Badge":
			fmt.Fprintf(&b, "\n[Badge] %s\n", resolveBindableString(s.DataModel, comp["label"]))
		case "Callout":
			tone, _ := comp["tone"].(string)
			if tone == "" {
				tone = "info"
			}
			ct := resolveBindableString(s.DataModel, comp["title"])
			body := resolveBindableString(s.DataModel, comp["text"])
			if ct != "" {
				fmt.Fprintf(&b, "\n[Callout (%s)] %s: %s\n", tone, ct, body)
			} else {
				fmt.Fprintf(&b, "\n[Callout (%s)] %s\n", tone, body)
			}
		case "Details":
			sum := resolveBindableString(s.DataModel, comp["summary"])
			fmt.Fprintf(&b, "\n[Details] %s\n", sum)
		case "TaskCard":
			cid := resolveBindableString(s.DataModel, comp["cardId"])
			t := resolveBindableString(s.DataModel, comp["title"])
			st := resolveBindableString(s.DataModel, comp["status"])
			if st != "" {
				fmt.Fprintf(&b, "\n[TaskCard] %s [%s] %s\n", cid, st, t)
			} else {
				fmt.Fprintf(&b, "\n[TaskCard] %s %s\n", cid, t)
			}
		case "List":
			t, _ := comp["title"].(string)
			items := resolveArrayProp(s.DataModel, comp["items"], comp["itemsPath"])
			fmt.Fprintf(&b, "\n[List] %s (%d items)\n", t, len(items))
		case "Table":
			t, _ := comp["title"].(string)
			rows := resolveArrayProp(s.DataModel, comp["rows"], comp["rowsPath"])
			fmt.Fprintf(&b, "\n[Table] %s (%d rows)\n", t, len(rows))
		case "CodeBlock":
			lang, _ := comp["language"].(string)
			t, _ := comp["title"].(string)
			fmt.Fprintf(&b, "\n[CodeBlock (%s)] %s\n", lang, t)
		case "KeyValue":
			t, _ := comp["title"].(string)
			fmt.Fprintf(&b, "\n[KeyValue] %s\n", t)
		case "Progress":
			lbl := resolveBindableString(s.DataModel, comp["label"])
			val := comp["value"]
			if path, ok := comp["valuePath"].(string); ok && path != "" {
				val, _ = GetPointer(s.DataModel, path)
			} else if m, ok := val.(map[string]any); ok {
				if p, ok := m["path"].(string); ok {
					val, _ = GetPointer(s.DataModel, p)
				}
			}
			fmt.Fprintf(&b, "\n[Progress] %s: %v\n", lbl, val)
		case "Chart":
			ct, _ := comp["chartType"].(string)
			t := resolveBindableString(s.DataModel, comp["title"])
			if t == "" {
				t = ct
			}
			if series, ok := comp["series"].([]any); ok {
				fmt.Fprintf(&b, "\n[Chart (%s)] %s (%d series)\n", ct, t, len(series))
			} else {
				pts := resolveArrayProp(s.DataModel, comp["data"], comp["dataPath"])
				fmt.Fprintf(&b, "\n[Chart (%s)] %s (%d points)\n", ct, t, len(pts))
			}
		case "Image", "Audio", "Video":
			alt, _ := comp["alt"].(string)
			fmt.Fprintf(&b, "\n[%s] %s\n", kind, alt)
		case "TextField", "TextArea", "Select", "Checkbox", "Switch", "Slider":
			lbl, _ := comp["label"].(string)
			path, _ := comp["valuePath"].(string)
			val, _ := GetPointer(s.DataModel, path)
			fmt.Fprintf(&b, "\n[%s] %s: %v\n", kind, lbl, val)
		case "Button":
			lbl, _ := comp["label"].(string)
			act, _ := comp["actionName"].(string)
			fmt.Fprintf(&b, "\n[Button] %s (%s)\n", lbl, act)
		case "DecisionCard":
			t, _ := comp["title"].(string)
			path, _ := comp["selectionPath"].(string)
			sel, _ := GetPointer(s.DataModel, path)
			fmt.Fprintf(&b, "\n[DecisionCard] %s (selected: %v)\n", t, sel)
		case "CommentBox":
			lbl, _ := comp["label"].(string)
			path, _ := comp["valuePath"].(string)
			val, _ := GetPointer(s.DataModel, path)
			fmt.Fprintf(&b, "\n[CommentBox] %s: %v\n", lbl, val)
		}
	}
	return strings.TrimSpace(b.String())
}

func resolveArrayProp(model map[string]any, literal any, pathRaw any) []any {
	if arr, ok := literal.([]any); ok {
		return arr
	}
	if p, ok := pathRaw.(string); ok && p != "" {
		if resolved, exists := GetPointer(model, p); exists {
			if arr, ok := resolved.([]any); ok {
				return arr
			}
		}
	}
	return nil
}
