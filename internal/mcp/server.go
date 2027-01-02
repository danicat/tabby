// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/a2ui"
	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxSubscriptionsPerSession = 128
	maxTotalSubscriptions      = 1024
)

// Server exposes Tabby over MCP (stdio and Streamable HTTP).
type Server struct {
	srv         *sdkmcp.Server
	repo        store.Repository
	storage     StorageController
	backend     backend.Backend
	orch        Orchestrator
	appHTML     []byte
	appHTMLPath string
	uploadDir   string
	binTracker  *binaryTracker
	catalog     *a2ui.Catalog

	settingsRev                 atomic.Uint64
	storageChangedAtSettingsRev atomic.Uint64

	miniAppsMu         sync.Mutex
	registeredMiniApps map[string]bool
	inlinePlanMeta     sdkmcp.Meta
	inlineReviewMeta   sdkmcp.Meta
	inlineRetroMeta    sdkmcp.Meta
	inlineReleasesMeta sdkmcp.Meta
	inlineCanvasMeta   sdkmcp.Meta

	subMu sync.Mutex
	subs  map[*sdkmcp.ServerSession]map[string]struct{}

	uploadMu     sync.Mutex
	uploads      map[string]*stagedUpload
	uploadReaper *time.Timer
	uploadClosed bool
}

// New constructs a single-board Tabby MCP server with core model-visible tools,
// dynamically toggled inline mini-app tools, 5 app-only transport tools,
// 2 subscribable core resources, 0 prompts, and the ui://tabby/app.html,
// ui://tabby/plan.html, ui://tabby/review.html, ui://tabby/retro.html, and
// ui://tabby/releases.html MCP App resources.
func New(cfg Config) (*Server, error) {
	if cfg.Repo == nil {
		return nil, errors.New("mcp server requires a non-nil repository")
	}
	if cfg.Backend == nil {
		return nil, errors.New("mcp server requires a non-nil backend")
	}
	version := strings.TrimSpace(cfg.Version)
	if version == "" {
		version = "dev"
	}

	catalog, err := a2ui.LoadCatalog()
	if err != nil {
		return nil, fmt.Errorf("load tabby_canvas A2UI catalog: %w", err)
	}

	s := &Server{
		repo:               cfg.Repo,
		storage:            cfg.Storage,
		backend:            cfg.Backend,
		orch:               cfg.Orchestrator,
		appHTML:            cfg.AppHTML,
		appHTMLPath:        strings.TrimSpace(cfg.AppHTMLPath),
		uploadDir:          strings.TrimSpace(cfg.UploadDir),
		binTracker:         newDefaultBinaryTracker(),
		catalog:            catalog,
		registeredMiniApps: make(map[string]bool),
		subs:               make(map[*sdkmcp.ServerSession]map[string]struct{}),
		uploads:            make(map[string]*stagedUpload),
	}
	s.settingsRev.Store(1)

	// Explicitly pass an empty ServerCapabilities struct so deprecated
	// notifications/message logging (SEP-2577) is never advertised.
	s.srv = sdkmcp.NewServer(
		&sdkmcp.Implementation{Name: "tabby", Version: version},
		&sdkmcp.ServerOptions{
			Capabilities:       &sdkmcp.ServerCapabilities{},
			SubscribeHandler:   s.handleSubscribe,
			UnsubscribeHandler: s.handleUnsubscribe,
		},
	)

	if err := s.registerUIResource(); err != nil {
		return nil, err
	}
	if err := s.registerTools(); err != nil {
		return nil, err
	}
	s.registerResources()

	return s, nil
}

// MCPServer returns the underlying official MCP Go SDK server.
func (s *Server) MCPServer() *sdkmcp.Server { return s.srv }

// SetOrchestrator attaches an orchestrator created after server construction.
func (s *Server) SetOrchestrator(o Orchestrator) { s.orch = o }

func (s *Server) storageStatus() domain.StorageStatus {
	if s.storage != nil {
		return s.storage.Status()
	}
	return domain.StorageStatus{
		Mode:      domain.StorageModeLocal,
		SyncState: "local",
	}
}

func (s *Server) reloadRecommended() bool {
	return s.binTracker.ReloadRecommended()
}

// Close cleans up any in-flight staged upload temp files.
func (s *Server) Close() error {
	s.uploadMu.Lock()
	s.uploadClosed = true
	if s.uploadReaper != nil {
		s.uploadReaper.Stop()
		s.uploadReaper = nil
	}
	paths := make([]string, 0, len(s.uploads))
	for id, st := range s.uploads {
		paths = append(paths, st.path)
		delete(s.uploads, id)
	}
	s.uploadMu.Unlock()
	for _, p := range paths {
		_ = os.Remove(p)
	}
	return nil
}

// StreamableHTTPHandler returns an http.Handler implementing MCP Streamable HTTP
// protected against cross-origin browser requests.
func (s *Server) StreamableHTTPHandler() http.Handler {
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return s.srv
	}, nil)
	return http.NewCrossOriginProtection().Handler(handler)
}

func (s *Server) registerUIResource() error {
	if err := mcpui.AddUIResourceFunc(
		s.srv,
		AppResourceURI,
		"Tabby",
		s.loadAppHTML,
		mcpui.ResourceMetaOptions{
			PrefersBorder: new(false),
		},
	); err != nil {
		return err
	}
	if err := mcpui.AddUIResourceFunc(
		s.srv,
		PlanResourceURI,
		"Tabby Sprint Planner",
		s.loadAppHTML,
		mcpui.ResourceMetaOptions{
			PrefersBorder: new(false),
			Scrollable:    new(false),
		},
	); err != nil {
		return err
	}
	if err := mcpui.AddUIResourceFunc(
		s.srv,
		ReviewResourceURI,
		"Tabby Review",
		s.loadAppHTML,
		mcpui.ResourceMetaOptions{
			PrefersBorder: new(false),
			Scrollable:    new(false),
		},
	); err != nil {
		return err
	}
	if err := mcpui.AddUIResourceFunc(
		s.srv,
		RetroResourceURI,
		"Tabby Retrospective",
		s.loadAppHTML,
		mcpui.ResourceMetaOptions{
			PrefersBorder: new(false),
			Scrollable:    new(false),
		},
	); err != nil {
		return err
	}
	if err := mcpui.AddUIResourceFunc(
		s.srv,
		ReleasesResourceURI,
		"Tabby Releases",
		s.loadAppHTML,
		mcpui.ResourceMetaOptions{
			PrefersBorder: new(false),
			Scrollable:    new(false),
		},
	); err != nil {
		return err
	}
	return mcpui.AddUIResourceFunc(
		s.srv,
		CanvasResourceURI,
		"Tabby Canvas",
		s.loadAppHTML,
		mcpui.ResourceMetaOptions{
			PrefersBorder: new(false),
			Scrollable:    new(false),
		},
	)
}

func (s *Server) loadAppHTML(_ context.Context) ([]byte, error) {
	if s.appHTMLPath != "" {
		raw, err := os.ReadFile(s.appHTMLPath)
		if err != nil {
			return nil, fmt.Errorf("read TABBY_APP_HTML %q: %w", s.appHTMLPath, err)
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("TABBY_APP_HTML %q is empty", s.appHTMLPath)
		}
		return raw, nil
	}
	if len(s.appHTML) == 0 {
		return nil, errors.New("embedded Tabby UI HTML is empty; rebuild ui/dist/app.html before running")
	}
	return s.appHTML, nil
}

func (s *Server) registerTools() error {
	openMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		ResourceURI: AppResourceURI,
		Visibility:  []string{"model", "app"},
		Entrypoints: []mcpui.Entrypoint{
			{Type: "global", Title: "Tabby"},
			{Type: "aux_pane", Title: "Tabby", HideFloatingComposer: true},
		},
	})
	if err != nil {
		return fmt.Errorf("build open_tabby metadata: %w", err)
	}
	inlinePlanMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		ResourceURI: PlanResourceURI,
		Visibility:  []string{"model", "app"},
	})
	if err != nil {
		return fmt.Errorf("build tabby_plan metadata: %w", err)
	}
	s.inlinePlanMeta = inlinePlanMeta
	inlineReviewMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		ResourceURI: ReviewResourceURI,
		Visibility:  []string{"model", "app"},
	})
	if err != nil {
		return fmt.Errorf("build tabby_review metadata: %w", err)
	}
	s.inlineReviewMeta = inlineReviewMeta
	inlineRetroMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		ResourceURI: RetroResourceURI,
		Visibility:  []string{"model", "app"},
	})
	if err != nil {
		return fmt.Errorf("build tabby_retro metadata: %w", err)
	}
	s.inlineRetroMeta = inlineRetroMeta
	inlineReleasesMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		ResourceURI: ReleasesResourceURI,
		Visibility:  []string{"model", "app"},
	})
	if err != nil {
		return fmt.Errorf("build tabby_releases metadata: %w", err)
	}
	s.inlineReleasesMeta = inlineReleasesMeta
	inlineCanvasMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		ResourceURI: CanvasResourceURI,
		Visibility:  []string{"model", "app"},
	})
	if err != nil {
		return fmt.Errorf("build tabby_canvas metadata: %w", err)
	}
	s.inlineCanvasMeta = inlineCanvasMeta
	modelAppMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		Visibility: []string{"model", "app"},
	})
	if err != nil {
		return fmt.Errorf("build tool metadata: %w", err)
	}
	appOnlyMeta, err := mcpui.ToolMeta(mcpui.ToolMetaOptions{
		Visibility: []string{"app"},
	})
	if err != nil {
		return fmt.Errorf("build app-only tool metadata: %w", err)
	}

	// Core model-visible tools (inline mini-app tools are registered dynamically below).
	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "open_tabby",
		Title:       "Tabby",
		Description: "Open the Tabby board UI (optionally focused on card_id) and return the board, cards, workspaces, workflows, tags, attention queue, and live runs.",
		Meta:        openMeta,
	}, s.handleOpenTabby)

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "tabby_query",
		Description: "Read Tabby state with readable text and structured data. Views: board (columns, attention queue, live runs, and filtered or paged cards), card (full card description, facts, media with local blob_path when available, and event history with optional event_limit), and runs (active automated runs and live worker logs by run_id or card_id).",
		Meta:        modelAppMeta,
	}, s.handleQuery)

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "tabby_card",
		Description: "Manage Tabby cards. Actions: create, update, move, reorder, archive, unarchive, archive_column (marks_done columns only), delete, clear_column, remove_media, cancel_run, and retry_run.",
		Meta:        modelAppMeta,
	}, s.handleCard)

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "tabby_note",
		Description: "Append a comment or file attachment to a Tabby card via body, media_base64 (inline payload up to 5 MiB), media_path (local file streamed from disk), or media_blob_ids. For showcase videos, use the canonical filename showcase.mp4. When updating an existing showcase, report, or screenshot, reuse the exact existing filename via media_name (never add _v2, _qa, _final, _verified, or _fixed suffixes) so revisions stack cleanly into version lineage.",
		Meta:        modelAppMeta,
	}, s.handleNote)

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "tabby_config",
		Description: "Read or configure Tabby settings, Google Cloud Storage backend (local, backup, or remote), columns, workflows, tags, reusable prompts, backend health, and orphan blob cleanup. Actions: get, update (theme, show_prompts, mini_apps, excluded_release_workspaces, enable_gcs_storage, storage, default_model, workspace_roots, locked, columns, column_patch), backup_now, restore_backup, gc_blobs, create_column, reorder_columns, health, list_workflows, save_workflow, delete_workflow, list_tags, save_tag, delete_tag, list_prompts, save_prompt, and delete_prompt.",
		Meta:        modelAppMeta,
	}, s.handleConfig)

	// Dynamically register enabled inline mini-app tools based on persisted Settings.
	settings, err := s.repo.GetSettings(context.Background())
	if err != nil {
		return fmt.Errorf("load settings for mini-app tools: %w", err)
	}
	s.syncMiniAppTools(settings)

	// 5 app-only transport tools (visibility: ["app"] + io.modelcontextprotocol/ui session gate).
	mcpui.AddAppTool(s.srv, &sdkmcp.Tool{
		Name:        "app_sync",
		Description: "Poll revision-gated board and settings deltas for the open Tabby UI.",
		Meta:        appOnlyMeta,
	}, s.handleAppSync)

	mcpui.AddAppTool(s.srv, &sdkmcp.Tool{
		Name:        "app_fetch_media",
		Description: "Stream chunks of an attached file blob for inline rendering in the Tabby UI.",
		Meta:        appOnlyMeta,
	}, s.handleAppFetchMedia)

	mcpui.AddAppTool(s.srv, &sdkmcp.Tool{
		Name:        "app_upload_media",
		Description: "Upload a file attachment in chunks from the Tabby UI and return a verified MediaRef.",
		Meta:        appOnlyMeta,
	}, s.handleAppUploadMedia)

	mcpui.AddAppTool(s.srv, &sdkmcp.Tool{
		Name:        "app_save_media",
		Description: "Save an attached file blob to the user's chosen $HOME-confined directory and return the saved file path.",
		Meta:        appOnlyMeta,
	}, s.handleAppSaveMedia)

	mcpui.AddAppTool(s.srv, &sdkmcp.Tool{
		Name:        "app_list_dirs",
		Description: "Browse subdirectories inside the user's home directory for selecting a save destination in the Tabby UI.",
		Meta:        appOnlyMeta,
	}, s.handleAppListDirs)

	return nil
}

// syncMiniAppTools registers newly enabled inline mini-app tools and unregisters
// newly disabled ones. The underlying MCP SDK automatically emits
// notifications/tools/list_changed to connected clients when tools are added or removed.
func (s *Server) syncMiniAppTools(settings domain.Settings) {
	s.miniAppsMu.Lock()
	defer s.miniAppsMu.Unlock()

	var toRemove []string
	for _, def := range domain.RegisteredMiniApps() {
		want := settings.IsMiniAppEnabled(def.ID)
		have := s.registeredMiniApps[def.ID]
		if want && !have {
			s.addMiniAppToolLocked(def.ID)
			s.registeredMiniApps[def.ID] = true
		} else if !want && have {
			toRemove = append(toRemove, def.ID)
			delete(s.registeredMiniApps, def.ID)
		}
	}
	if len(toRemove) > 0 {
		s.srv.RemoveTools(toRemove...)
	}
}

func (s *Server) addMiniAppToolLocked(id string) {
	switch id {
	case domain.MiniAppPlan:
		sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
			Name:        domain.MiniAppPlan,
			Title:       "Tabby Sprint Planner",
			Description: "Render a compact 3-tab inline planner (Backlog, Ready, Discuss) directly in chat with card TL;DRs so the user can move cards freely between tabs, add new ideas to Discuss, and send their plan back to chat.",
			Meta:        s.inlinePlanMeta,
		}, s.handlePlan)
	case domain.MiniAppReview:
		sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
			Name:        domain.MiniAppReview,
			Title:       "Tabby Review",
			Description: "Render a compact inline review card directly in chat for cards waiting on human approval or escalation triage so the user can choose Approve, Reject (with reason), Discuss, or Hold per card and send all decisions in one reply.",
			Meta:        s.inlineReviewMeta,
		}, s.handleReview)
	case domain.MiniAppRetro:
		sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
			Name:        domain.MiniAppRetro,
			Title:       "Tabby Retrospective",
			Description: "Render a compact 2-tab inline retrospective mini-app (Signals and Proposals) directly in chat with Go-computed board friction signals (bounces, escalations/timeouts, zero-media QA passes) and one-click Apply, Discuss, or Skip proposal decisions.",
			Meta:        s.inlineRetroMeta,
		}, s.handleRetro)
	case domain.MiniAppReleases:
		sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
			Name:        domain.MiniAppReleases,
			Title:       "Tabby Releases",
			Description: "Render a context-aware inline Release Control Center directly in chat: focused single-project Release Workbench (workspace or card_id), multi-project Release Wave with one tab per project (workspaces or card_ids), or full 3-tab Portfolio Snapshot (In Progress, Pending, Released) when unscoped.",
			Meta:        s.inlineReleasesMeta,
		}, s.handleReleases)
	case domain.MiniAppCanvas:
		sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
			Name:        domain.MiniAppCanvas,
			Title:       "Tabby Canvas",
			Description: "Render a compact A2UI v1.0 inline surface in chat (<= 800 px) from compact Express syntax (express) or raw A2UI v1.0 wire JSON (messages). Catalog: Column, Row, Card, Grid, Tabs, Divider, Callout, Details, Heading, Text, Badge, List, Table, KeyValue, Progress, CodeBlock, Chart (bar/horizontalBar/line/pie/donut), safe Image/SVG, Video, Audio, TextField, TextArea, Select, Checkbox, Switch, Slider, Button, ActionBar, DecisionCard, CommentBox, and TaskCard. Read tabby://canvas/catalog for the full schema.",
			Meta:        s.inlineCanvasMeta,
		}, s.handleCanvas)
	}
}

func (s *Server) pruneClosedSessionsLocked() {
	if len(s.subs) == 0 {
		return
	}
	live := make(map[*sdkmcp.ServerSession]struct{})
	for sess := range s.srv.Sessions() {
		live[sess] = struct{}{}
	}
	for sess := range s.subs {
		if _, ok := live[sess]; !ok {
			delete(s.subs, sess)
		}
	}
}

func (s *Server) totalSubscriptionsLocked() int {
	total := 0
	for _, set := range s.subs {
		total += len(set)
	}
	return total
}

func (s *Server) handleSubscribe(ctx context.Context, req *sdkmcp.SubscribeRequest) error {
	uri := req.Params.URI
	if !isValidResourceURI(uri) {
		return fmt.Errorf("cannot subscribe to unknown resource %q", uri)
	}
	if cardID, ok := parseCardResourceURI(uri); ok {
		if _, err := s.repo.GetCard(ctx, cardID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return sdkmcp.ResourceNotFoundError(uri)
			}
			return err
		}
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	s.pruneClosedSessionsLocked()
	if req.Session != nil {
		set := s.subs[req.Session]
		if _, exists := set[uri]; exists {
			return nil
		}
		if len(set) >= maxSubscriptionsPerSession {
			return fmt.Errorf("subscription limit reached (%d per session)", maxSubscriptionsPerSession)
		}
		if s.totalSubscriptionsLocked() >= maxTotalSubscriptions {
			return fmt.Errorf("global subscription limit reached (%d)", maxTotalSubscriptions)
		}
		if set == nil {
			set = make(map[string]struct{})
			s.subs[req.Session] = set
		}
		set[uri] = struct{}{}
	}
	return nil
}

func (s *Server) handleUnsubscribe(_ context.Context, req *sdkmcp.UnsubscribeRequest) error {
	uri := req.Params.URI
	s.subMu.Lock()
	if req.Session != nil {
		if set := s.subs[req.Session]; set != nil {
			delete(set, uri)
			if len(set) == 0 {
				delete(s.subs, req.Session)
			}
		}
	}
	s.pruneClosedSessionsLocked()
	s.subMu.Unlock()
	return nil
}

// OnOrchestratorChange notifies subscribed MCP clients when the embedded
// orchestrator mutates the board. Safe to pass directly as runtime.Config.OnChange.
func (s *Server) OnOrchestratorChange() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.notifyResources(ctx)
}

func (s *Server) notifyBoardChanged(ctx context.Context, cardIDs ...string) {
	s.notifyResources(ctx, cardIDs...)
	if s.orch != nil {
		s.orch.Notify()
	}
}

func (s *Server) notifyResources(ctx context.Context, cardIDs ...string) {
	uris := []string{"tabby://board"}
	if len(cardIDs) > 0 {
		seen := make(map[string]struct{}, len(cardIDs))
		for _, id := range cardIDs {
			if id != "" {
				uri := "tabby://cards/" + id
				if _, ok := seen[uri]; !ok {
					seen[uri] = struct{}{}
					uris = append(uris, uri)
				}
			}
		}
	} else {
		const prefix = "tabby://cards/"
		seen := make(map[string]struct{})
		s.subMu.Lock()
		s.pruneClosedSessionsLocked()
		for _, set := range s.subs {
			for uri := range set {
				if strings.HasPrefix(uri, prefix) {
					if _, ok := seen[uri]; !ok {
						seen[uri] = struct{}{}
						uris = append(uris, uri)
					}
				}
			}
		}
		s.subMu.Unlock()
	}
	for _, uri := range uris {
		if ctx.Err() != nil {
			break
		}
		_ = s.srv.ResourceUpdated(ctx, &sdkmcp.ResourceUpdatedNotificationParams{URI: uri})
	}
}
