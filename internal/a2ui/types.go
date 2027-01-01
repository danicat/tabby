// SPDX-License-Identifier: Apache-2.0

package a2ui

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// CatalogID is the canonical A2UI v1.0 catalog identifier for Tabby Canvas.
const CatalogID = "https://tabby.danicat.dev/catalog/v1"

//go:embed catalog_definition.json
var rawCatalog []byte

// Catalog describes the embedded A2UI v1.0 catalog schema.
type Catalog struct {
	Schema      string                   `json:"$schema"`
	CatalogID   string                   `json:"catalogId"`
	A2UIVersion string                   `json:"a2uiVersion"`
	Title       string                   `json:"title"`
	Description string                   `json:"description"`
	Components  map[string]ComponentSpec `json:"components"`
}

// ComponentSpec describes a catalog component and its properties.
type ComponentSpec struct {
	Description string                  `json:"description"`
	Required    []string                `json:"required"`
	Properties  map[string]PropertySpec `json:"properties"`
}

// PropertySpec describes a single property constraint in catalog_definition.json.
type PropertySpec struct {
	Type      any      `json:"type,omitempty"`
	Const     string   `json:"const,omitempty"`
	Enum      []string `json:"enum,omitempty"`
	Pattern   string   `json:"pattern,omitempty"`
	MinLength int      `json:"minLength,omitempty"`
	MinItems  int      `json:"minItems,omitempty"`
	Minimum   *float64 `json:"minimum,omitempty"`
	Maximum   *float64 `json:"maximum,omitempty"`
}

// Message is a single A2UI v1.0 wire envelope.
// Exactly one field must be non-nil.
type Message struct {
	CreateSurface    *CreateSurface    `json:"createSurface,omitempty"`
	UpdateComponents *UpdateComponents `json:"updateComponents,omitempty"`
	UpdateDataModel  *UpdateDataModel  `json:"updateDataModel,omitempty"`
}

// CreateSurface initializes a named A2UI surface bound to a catalog.
type CreateSurface struct {
	SurfaceID  string `json:"surfaceId"`
	CatalogID  string `json:"catalogId,omitempty"`
	Title      string `json:"title,omitempty"`
	Mode       string `json:"mode,omitempty"`
	LockOnSend *bool  `json:"lockOnSend,omitempty"`
}

// UpdateComponents replaces or updates the component definitions on a surface.
type UpdateComponents struct {
	SurfaceID  string           `json:"surfaceId"`
	Components []map[string]any `json:"components"`
}

// UpdateDataModel updates the bound JSON data model at a JSON Pointer path.
type UpdateDataModel struct {
	SurfaceID string `json:"surfaceId"`
	Path      string `json:"path,omitempty"`
	Value     any    `json:"value"`
}

// Surface is the canonical server-side state of an A2UI v1.0 inline surface.
type Surface struct {
	SurfaceID  string           `json:"surfaceId"`
	CatalogID  string           `json:"catalogId"`
	Title      string           `json:"title"`
	Mode       string           `json:"mode"`
	LockOnSend bool             `json:"lockOnSend"`
	Components []map[string]any `json:"components"`
	DataModel  map[string]any   `json:"dataModel"`
	Locked     bool             `json:"locked"`
	UpdatedAt  string           `json:"updatedAt"`
}

// LoadCatalog parses and returns the embedded A2UI v1.0 catalog definition.
func LoadCatalog() (*Catalog, error) {
	var def Catalog
	if err := json.Unmarshal(rawCatalog, &def); err != nil {
		return nil, fmt.Errorf("parse embedded catalog_definition.json: %w", err)
	}
	if def.CatalogID != CatalogID {
		return nil, fmt.Errorf("unexpected catalogId %q, want %q", def.CatalogID, CatalogID)
	}
	return &def, nil
}

// RawCatalogJSON returns a copy of the embedded catalog_definition.json bytes.
func RawCatalogJSON() []byte {
	out := make([]byte, len(rawCatalog))
	copy(out, rawCatalog)
	return out
}

// Summary returns a concise plain-text overview of the catalog.
func (c *Catalog) Summary() string {
	names := make([]string, 0, len(c.Components))
	for name := range c.Components {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	fmt.Fprintf(&b, "%s (A2UI v%s)\nCatalog ID: %s\nComponents (%d):\n", c.Title, c.A2UIVersion, c.CatalogID, len(names))
	for _, name := range names {
		spec := c.Components[name]
		fmt.Fprintf(&b, "- %s: %s (required: %s)\n", name, spec.Description, strings.Join(spec.Required, ", "))
	}
	return strings.TrimSpace(b.String())
}
