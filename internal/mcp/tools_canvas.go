// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"strings"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/a2ui"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) handleCanvas(ctx context.Context, _ *sdkmcp.CallToolRequest, in CanvasInput) (*sdkmcp.CallToolResult, CanvasOutput, error) {
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return toolErr[CanvasOutput](err)
	}
	if !settings.IsMiniAppEnabled(domain.MiniAppCanvas) {
		return mcpui.ErrorResult("tabby_canvas is currently disabled in Settings. Enable inline mini-apps or tabby_canvas in Settings or tabby_config to use it."), CanvasOutput{}, nil
	}

	hasExpress := strings.TrimSpace(in.Express) != ""
	hasMessages := len(in.Messages) > 0
	if hasExpress && hasMessages {
		return mcpui.ErrorResult("Provide either \"express\" (compact syntax) or \"messages\" (raw A2UI v1.0 wire JSON), not both."), CanvasOutput{}, nil
	}
	if !hasExpress && !hasMessages {
		return mcpui.ErrorResult("Provide either \"express\" (compact syntax) or \"messages\" (raw A2UI v1.0 wire JSON). Read tabby://canvas/catalog for the component schema."), CanvasOutput{}, nil
	}

	var msgs []a2ui.Message
	if hasExpress {
		compiled, compileErr := a2ui.CompileExpress(s.catalog, in.Express)
		if compileErr != nil {
			return mcpui.ErrorResult("Express compilation failed: %v", compileErr), CanvasOutput{}, nil
		}
		msgs = compiled
	} else {
		msgs = in.Messages
	}

	surf, err := a2ui.BuildSurface(s.catalog, msgs)
	if err != nil {
		return mcpui.ErrorResult("A2UI validation failed: %v", err), CanvasOutput{}, nil
	}

	tags, err := s.repo.ListTags(ctx)
	if err != nil {
		return toolErr[CanvasOutput](err)
	}
	rev, err := s.repo.Revision(ctx)
	if err != nil {
		return toolErr[CanvasOutput](err)
	}

	out := CanvasOutput{
		Surface:  "canvas",
		Settings: settings,
		Tags:     tags,
		Canvas:   surf,
		Revision: rev,
	}

	return mcpui.StructuredResult(a2ui.FormatPlainText(surf), out)
}
