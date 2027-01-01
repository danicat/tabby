// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/danicat/tabby/internal/a2ui"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerResources() {
	s.srv.AddResource(&sdkmcp.Resource{
		URI:         "tabby://board",
		Name:        "Tabby Board",
		Description: "Board configuration, ordered card summaries, workspaces, workflows, tags, attention queue, and live runs.",
		MIMEType:    "application/json",
	}, s.readBoardResource)

	s.srv.AddResource(&sdkmcp.Resource{
		URI:         CanvasCatalogResourceURI,
		Name:        "Tabby Canvas Catalog",
		Description: "Full A2UI v1.0 component schema catalog for tabby_canvas (layout, Details, data, SVG charts, safe media, forms, DecisionCard, and TaskCard).",
		MIMEType:    "application/json",
	}, s.readCanvasCatalogResource)

	s.srv.AddResourceTemplate(&sdkmcp.ResourceTemplate{
		URITemplate: "tabby://cards/{card_id}",
		Name:        "Tabby Card",
		Description: "Full card specification, workspace, tags, verified facts, media, and event log.",
		MIMEType:    "application/json",
	}, s.readCardResource)
}

func (s *Server) readBoardResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	snap, err := s.loadBoardSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return jsonResource(req.Params.URI, map[string]any{
		"board":      snap.board,
		"cards":      snap.cards,
		"workspaces": snap.workspaces,
		"workflows":  snap.workflows,
		"tags":       snap.tags,
		"prompts":    snap.prompts,
		"attention":  snap.attention,
		"live_runs":  snap.liveRuns,
		"revision":   snap.board.Revision,
	})
}

func (s *Server) readCardResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	cardID, ok := parseCardResourceURI(req.Params.URI)
	if !ok {
		return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
	}
	card, err := s.repo.GetCard(ctx, cardID)
	if err != nil {
		return nil, err
	}
	rev, err := s.repo.Revision(ctx)
	if err != nil {
		return nil, err
	}
	return jsonResource(req.Params.URI, map[string]any{
		"revision": rev,
		"card":     card,
	})
}

func jsonResource(uri string, payload any) (*sdkmcp.ReadResourceResult, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{
			{
				URI:      uri,
				MIMEType: "application/json",
				Text:     string(raw),
			},
		},
	}, nil
}

func (s *Server) readCanvasCatalogResource(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{
			{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(a2ui.RawCatalogJSON()),
			},
		},
	}, nil
}

func isValidResourceURI(uri string) bool {
	if uri == "tabby://board" || uri == CanvasCatalogResourceURI {
		return true
	}
	_, ok := parseCardResourceURI(uri)
	return ok
}

func parseCardResourceURI(uri string) (string, bool) {
	id, ok := strings.CutPrefix(uri, "tabby://cards/")
	if !ok || !domain.IsSafePathSegment(id) {
		return "", false
	}
	return id, true
}
