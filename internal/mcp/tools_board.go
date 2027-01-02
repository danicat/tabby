// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) handleOpenTabby(ctx context.Context, _ *sdkmcp.CallToolRequest, in OpenTabbyInput) (*sdkmcp.CallToolResult, OpenTabbyOutput, error) {
	settings, err := s.repo.GetSettings(ctx)
	if err != nil {
		return toolErr[OpenTabbyOutput](err)
	}
	snap, err := s.loadBoardSnapshot(ctx)
	if err != nil {
		return toolErr[OpenTabbyOutput](err)
	}
	reloadRecommended := s.reloadRecommended()
	out := OpenTabbyOutput{
		Backend:           s.backend.Name(),
		Storage:           s.storageStatus(),
		ReloadRecommended: reloadRecommended,
		Settings:          settings,
		Board:             snap.board,
		Cards:             snap.cards,
		Workspaces:        snap.workspaces,
		Workflows:         snap.workflows,
		Tags:              snap.tags,
		Prompts:           snap.prompts,
		Attention:         snap.attention,
		LiveRuns:          snap.liveRuns,
		ArchivedCount:     snap.archivedCount,
		SelectedCardID:    strings.TrimSpace(in.CardID),
		Revision:          snap.board.Revision,
		SettingsRevision:  s.settingsRev.Load(),
	}
	summary := fmt.Sprintf("Opened Tabby (%s backend): %d card(s), %d workspace(s), %d workflow(s), %d tag(s), %d item(s) need attention.",
		out.Backend, len(out.Cards), len(out.Workspaces), len(out.Workflows), len(out.Tags), len(out.Attention))
	if reloadRecommended {
		summary += " Update ready — reload plugin when idle."
	}
	return mcpui.StructuredResult(summary, out)
}

func (s *Server) handleQuery(ctx context.Context, _ *sdkmcp.CallToolRequest, in QueryInput) (*sdkmcp.CallToolResult, QueryOutput, error) {
	view := strings.ToLower(strings.TrimSpace(in.View))
	if view == "" {
		view = "board"
	}
	switch view {
	case "board":
		if in.Limit < 0 || in.Offset < 0 {
			return mcpui.ErrorResult("limit and offset must be non-negative."), QueryOutput{}, nil
		}
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[QueryOutput](err)
		}
		reloadRecommended := s.reloadRecommended()
		if in.SinceRevision > 0 && in.SinceRevision == b.Revision {
			changed := false
			return mcpui.StructuredResult(
				fmt.Sprintf("Board unchanged at revision %d.", b.Revision),
				QueryOutput{Changed: &changed, Revision: b.Revision, ReloadRecommended: reloadRecommended},
			)
		}
		snap, err := s.loadBoardDetails(ctx, b)
		if err != nil {
			return toolErr[QueryOutput](err)
		}
		col := strings.TrimSpace(in.Column)
		tag := strings.TrimSpace(in.Tag)
		query := strings.ToLower(strings.TrimSpace(in.Query))
		archMode := strings.ToLower(strings.TrimSpace(in.Archived))
		if archMode == "" {
			archMode = "exclude"
		}
		if archMode != "exclude" && archMode != "only" && archMode != "include" {
			return mcpui.ErrorResult("Invalid archived filter %q: use exclude, only, or include.", in.Archived), QueryOutput{}, nil
		}

		sourceFull := snap.fullCards
		sourceSums := snap.cards
		if archMode == "only" || archMode == "include" {
			archivedFull, archErr := s.repo.ListArchivedFullCards(ctx)
			if archErr != nil {
				return toolErr[QueryOutput](archErr)
			}
			archivedSums := make([]domain.CardSummary, len(archivedFull))
			for i, c := range archivedFull {
				archivedSums[i] = cardSummary(c)
			}
			if archMode == "only" {
				sourceFull = archivedFull
				sourceSums = archivedSums
			} else {
				sourceFull = append(append([]domain.Card(nil), snap.fullCards...), archivedFull...)
				sourceSums = append(append([]domain.CardSummary(nil), snap.cards...), archivedSums...)
			}
		}

		filtered := sourceSums
		if col != "" || tag != "" || query != "" {
			filtered = make([]domain.CardSummary, 0, len(sourceSums))
			for i, c := range sourceFull {
				if (col != "" && c.Column != col) || (tag != "" && !domain.HasTag(c.Tags, tag)) || !cardMatchesQuery(c, query) {
					continue
				}
				filtered = append(filtered, sourceSums[i])
			}
		}
		total := len(filtered)
		paged := slicePage(filtered, in.Offset, in.Limit)
		changed := true
		archCount := snap.archivedCount
		out := QueryOutput{
			Changed:           &changed,
			Revision:          b.Revision,
			ReloadRecommended: reloadRecommended,
			Board:             &b,
			Cards:             &paged,
			Workspaces:        &snap.workspaces,
			Workflows:         &snap.workflows,
			Tags:              &snap.tags,
			Prompts:           &snap.prompts,
			Attention:         &snap.attention,
			LiveRuns:          &snap.liveRuns,
			ArchivedCount:     &archCount,
			Total:             &total,
		}
		boardText := formatBoardQueryText(b, snap.cards, paged, total, in.Limit, snap.attention, snap.liveRuns)
		if reloadRecommended {
			boardText = "Update ready: rebuilt Tabby binary on disk (reload plugin when idle).\n" + boardText
		}
		return mcpui.StructuredResult(
			boardText,
			out,
		)

	case "card":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required when view is \"card\"."), QueryOutput{}, nil
		}
		if in.EventLimit < 0 {
			return mcpui.ErrorResult("event_limit must be non-negative."), QueryOutput{}, nil
		}
		card, err := s.repo.GetCard(ctx, cardID)
		if err != nil {
			return toolErr[QueryOutput](err)
		}
		rev, err := s.repo.Revision(ctx)
		if err != nil {
			return toolErr[QueryOutput](err)
		}
		s.enrichCardBlobPaths(&card)
		mediaRefs := collectCardMediaRefs(card)
		totalEvents := len(card.Events)
		var (
			totalEventsPtr   *int
			omittedEventsPtr *int
		)
		if in.EventLimit > 0 && totalEvents > in.EventLimit {
			card.Events = card.Events[totalEvents-in.EventLimit:]
			omitted := totalEvents - len(card.Events)
			totalEventsPtr = &totalEvents
			omittedEventsPtr = &omitted
		}
		return mcpui.StructuredResult(
			formatCardQueryText(card, mediaRefs, totalEvents, in.EventLimit),
			QueryOutput{
				Revision:      rev,
				Card:          &card,
				TotalEvents:   totalEventsPtr,
				OmittedEvents: omittedEventsPtr,
			},
		)

	case "runs":
		liveRuns := s.liveRuns()
		runID := strings.TrimSpace(in.RunID)
		targetCard := strings.TrimSpace(in.CardID)
		if runID == "" && targetCard != "" {
			for _, r := range liveRuns {
				if r.CardID == targetCard {
					runID = r.RunID
					break
				}
			}
		}
		var (
			logText      string
			promptText   string
			conversation *[]domain.ConversationEntry
		)
		if (runID != "" || targetCard != "") && s.orch != nil {
			if detail, ok := s.orch.RunDetail(runID, targetCard); ok {
				logText = detail.Log
				promptText = detail.Prompt
				if len(detail.Conversation) > 0 {
					conv := detail.Conversation
					conversation = &conv
				}
			} else if runID != "" {
				logText = s.orch.RunLog(runID)
			}
		}
		return mcpui.StructuredResult(
			formatRunsQueryText(liveRuns, logText),
			QueryOutput{
				LiveRuns:     &liveRuns,
				Log:          logText,
				Prompt:       promptText,
				Conversation: conversation,
			},
		)

	default:
		return mcpui.ErrorResult("Invalid view %q: use board, card, or runs.", in.View), QueryOutput{}, nil
	}
}

func (s *Server) resolveLocalBlobPath(blobID string) string {
	if resolver, ok := s.repo.(store.LocalBlobPathResolver); ok {
		if p, found := resolver.LocalBlobPath(blobID); found {
			return p
		}
	}
	return ""
}

func (s *Server) enrichCardBlobPaths(card *domain.Card) {
	if card == nil {
		return
	}
	if len(card.Media) > 0 {
		media := make([]domain.MediaRef, len(card.Media))
		copy(media, card.Media)
		for i := range media {
			media[i].BlobPath = s.resolveLocalBlobPath(media[i].BlobID)
		}
		card.Media = media
	}
	if len(card.Events) > 0 {
		events := make([]domain.Event, len(card.Events))
		copy(events, card.Events)
		for i := range events {
			if len(events[i].Media) == 0 {
				continue
			}
			em := make([]domain.MediaRef, len(events[i].Media))
			copy(em, events[i].Media)
			for j := range em {
				em[j].BlobPath = s.resolveLocalBlobPath(em[j].BlobID)
			}
			events[i].Media = em
		}
		card.Events = events
	}
}

func cardMatchesQuery(c domain.Card, q string) bool {
	if q == "" {
		return true
	}
	for _, field := range []string{c.ID, c.Title, c.Description, c.EnvPath()} {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	for _, t := range c.Tags {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	return false
}

func (s *Server) handleConfig(ctx context.Context, _ *sdkmcp.CallToolRequest, in ConfigInput) (*sdkmcp.CallToolResult, ConfigOutput, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "get":
		settings, err := s.repo.GetSettings(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		workspaces, err := s.repo.DiscoverWorkspaces(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workspaces == nil {
			workspaces = []domain.DiscoveredWorkspace{}
		}
		workflows, err := s.repo.ListWorkflows(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workflows == nil {
			workflows = []domain.Workflow{}
		}
		tags, err := s.repo.ListTags(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if tags == nil {
			tags = []domain.TagDef{}
		}
		prompts, err := s.repo.ListPrompts(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		b = withExplicitBoardLock(b)
		rev := s.settingsRev.Load()
		storageStatus := s.storageStatus()
		reloadRecommended := s.reloadRecommended()
		cfgText := formatConfigGetText(settings, rev, storageStatus, b, workspaces, workflows, tags, prompts)
		if reloadRecommended {
			cfgText = "Update ready: rebuilt Tabby binary on disk (reload plugin when idle).\n" + cfgText
		}
		return mcpui.StructuredResult(
			cfgText,
			ConfigOutput{
				OK:                true,
				Storage:           &storageStatus,
				ReloadRecommended: reloadRecommended,
				Settings:          &settings,
				SettingsRevision:  rev,
				Board:             &b,
				Workspaces:        &workspaces,
				Workflows:         &workflows,
				Tags:              &tags,
				Prompts:           &prompts,
			},
		)

	case "update":
		curSettings, err := s.repo.GetSettings(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		effectiveGCS := curSettings.EnableGCSStorage
		if in.EnableGCSStorage != nil {
			effectiveGCS = *in.EnableGCSStorage
		}

		curStatus := s.storageStatus()
		targetStorage := in.Storage
		if targetStorage != nil {
			targetMode := domain.StorageMode(strings.ToLower(strings.TrimSpace(string(targetStorage.Mode))))
			if targetMode != "" && targetMode != domain.StorageModeLocal && !effectiveGCS {
				return mcpui.ErrorResult("Google Cloud Storage is disabled. Enable it in Settings (enable_gcs_storage: true) before switching to backup or remote mode."), ConfigOutput{}, nil
			}
		}
		// Disabling the GCS feature flag while on backup or remote automatically returns to local storage.
		if in.EnableGCSStorage != nil && !*in.EnableGCSStorage && curStatus.Mode != domain.StorageModeLocal && targetStorage == nil {
			targetStorage = &domain.StorageConfig{
				Mode:     domain.StorageModeLocal,
				Bucket:   curStatus.Bucket,
				Prefix:   curStatus.Prefix,
				Endpoint: curStatus.Endpoint,
			}
		}

		wantStorage := targetStorage != nil
		wantSettings := strings.TrimSpace(in.Theme) != "" || in.ShowPrompts != nil || in.EnableGCSStorage != nil || in.MiniApps != nil || in.ExcludedReleaseWorkspaces != nil
		wantBoard := in.DefaultModel != nil || in.WorkspaceRoots != nil || in.Locked != nil || len(in.Columns) > 0 || in.ColumnPatch != nil

		if wantStorage && wantBoard {
			return mcpui.ErrorResult("Cannot modify board fields (default_model, workspace_roots, locked, columns, or column_patch) in the same call as switching storage; switch storage first."), ConfigOutput{}, nil
		}
		if len(in.Columns) > 0 && in.ColumnPatch != nil {
			return mcpui.ErrorResult("Cannot pass both columns and column_patch in the same update call; use columns to replace all columns or column_patch to patch one existing column."), ConfigOutput{}, nil
		}

		// Validate settings inputs before mutating storage so an invalid setting
		// (for example an unknown theme) never leaves the storage backend switched.
		if wantSettings {
			candidate := curSettings
			if strings.TrimSpace(in.Theme) != "" {
				candidate.Theme = strings.TrimSpace(in.Theme)
			}
			if in.ShowPrompts != nil {
				candidate.ShowPrompts = *in.ShowPrompts
			}
			if in.EnableGCSStorage != nil {
				candidate.EnableGCSStorage = *in.EnableGCSStorage
			}
			if in.MiniApps != nil {
				candidate.MiniApps = domain.MergeMiniApps(candidate.MiniApps, in.MiniApps)
			}
			if in.ExcludedReleaseWorkspaces != nil {
				candidate.ExcludedReleaseWorkspaces = domain.DedupeStrings(*in.ExcludedReleaseWorkspaces)
			}
			if err := domain.ValidateSettings(candidate); err != nil {
				return mcpui.ErrorResult("Invalid settings: %v.", err), ConfigOutput{}, nil
			}
		}

		storageChanged := false
		if wantStorage {
			if s.storage == nil {
				return mcpui.ErrorResult("Live storage reconfiguration is not enabled on this server."), ConfigOutput{}, nil
			}
			normTarget, err := domain.NormalizeStorageConfig(*targetStorage)
			if err != nil {
				return mcpui.ErrorResult("Invalid storage configuration: %v.", err), ConfigOutput{}, nil
			}
			switchingBackend := normTarget.Mode != curStatus.Mode ||
				(normTarget.Mode != domain.StorageModeLocal && (normTarget.Bucket != curStatus.Bucket || normTarget.Prefix != curStatus.Prefix || normTarget.Endpoint != curStatus.Endpoint))
			if switchingBackend && len(s.liveRuns()) > 0 {
				return mcpui.ErrorResult("Cannot switch storage backend while automated runs are active. Wait for active runs to finish or pause columns first."), ConfigOutput{}, nil
			}
			if _, err := s.storage.Configure(ctx, normTarget); err != nil {
				return toolErr[ConfigOutput](err)
			}
			storageChanged = true
		}

		settings, err := s.repo.GetSettings(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if wantSettings {
			if strings.TrimSpace(in.Theme) != "" {
				settings.Theme = strings.TrimSpace(in.Theme)
			}
			if in.ShowPrompts != nil {
				settings.ShowPrompts = *in.ShowPrompts
			}
			if in.EnableGCSStorage != nil {
				settings.EnableGCSStorage = *in.EnableGCSStorage
			}
			if in.MiniApps != nil {
				settings.MiniApps = domain.MergeMiniApps(settings.MiniApps, in.MiniApps)
			}
			if in.ExcludedReleaseWorkspaces != nil {
				settings.ExcludedReleaseWorkspaces = domain.DedupeStrings(*in.ExcludedReleaseWorkspaces)
			}
			if err := domain.ValidateSettings(settings); err != nil {
				return mcpui.ErrorResult("Invalid settings: %v.", err), ConfigOutput{}, nil
			}
		}

		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if wantBoard {
			if in.DefaultModel != nil {
				b.DefaultModel = strings.TrimSpace(*in.DefaultModel)
			}
			if in.WorkspaceRoots != nil {
				deduped := domain.DedupeStrings(*in.WorkspaceRoots)
				if err := domain.ValidateWorkspaceRoots(deduped); err != nil {
					return mcpui.ErrorResult("Invalid workspace_roots: %v.", err), ConfigOutput{}, nil
				}
				b.WorkspaceRoots = deduped
			}
			if in.Locked != nil {
				v := *in.Locked
				b.Locked = &v
			}
			if len(in.Columns) > 0 {
				if err := domain.ValidateColumns(in.Columns); err != nil {
					return mcpui.ErrorResult("Invalid columns: %v.", err), ConfigOutput{}, nil
				}
				if b.IsLocked() && columnsTopologyChanged(b.Columns, in.Columns) {
					return mcpui.ErrorResult("Board layout is locked. Unlock the board (locked: false) before creating, deleting, or reordering columns."), ConfigOutput{}, nil
				}
				b.Columns = in.Columns
			} else if in.ColumnPatch != nil {
				nextCols, err := applyColumnPatch(b.Columns, in.ColumnPatch)
				if err != nil {
					return mcpui.ErrorResult("Invalid column_patch: %v.", err), ConfigOutput{}, nil
				}
				b.Columns = nextCols
			}
			savedBoard, err := s.repo.SaveBoard(ctx, b)
			if err != nil {
				return toolErr[ConfigOutput](err)
			}
			b = savedBoard
		}
		b = withExplicitBoardLock(b)

		settingsRev := s.settingsRev.Load()
		if wantSettings {
			if err := s.repo.SaveSettings(ctx, settings); err != nil {
				return toolErr[ConfigOutput](err)
			}
			settings, err = s.repo.GetSettings(ctx)
			if err != nil {
				return toolErr[ConfigOutput](err)
			}
			s.syncMiniAppTools(settings)
			settingsRev = s.settingsRev.Add(1)
		} else if storageChanged {
			settingsRev = s.settingsRev.Add(1)
		}
		if storageChanged {
			s.storageChangedAtSettingsRev.Store(settingsRev)
		}

		if wantBoard || storageChanged {
			s.notifyBoardChanged(ctx)
		}

		workspaces, err := s.repo.DiscoverWorkspaces(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workspaces == nil {
			workspaces = []domain.DiscoveredWorkspace{}
		}
		workflows, err := s.repo.ListWorkflows(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workflows == nil {
			workflows = []domain.Workflow{}
		}
		tags, err := s.repo.ListTags(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if tags == nil {
			tags = []domain.TagDef{}
		}
		prompts, err := s.repo.ListPrompts(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		storageStatus := s.storageStatus()
		return mcpui.StructuredResult(
			fmt.Sprintf("Updated Tabby config (storage: %s, board revision %d, settings revision %d).", storageStatus.Mode, b.Revision, settingsRev),
			ConfigOutput{
				OK:               true,
				Storage:          &storageStatus,
				Settings:         &settings,
				SettingsRevision: settingsRev,
				Board:            &b,
				Workspaces:       &workspaces,
				Workflows:        &workflows,
				Tags:             &tags,
				Prompts:          &prompts,
			},
		)

	case "backup_now":
		if s.storage == nil {
			return mcpui.ErrorResult("Manual backup is only available in GCS backup mode."), ConfigOutput{}, nil
		}
		st, err := s.storage.BackupNow(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Backed up Tabby state to gs://%s/%s.", st.Bucket, st.Prefix),
			ConfigOutput{OK: true, Storage: &st},
		)

	case "restore_backup":
		if !in.Approved {
			return mcpui.ErrorResult("Restoring from GCS overwrites local board files and requires explicit human approval (approved: true)."), ConfigOutput{}, nil
		}
		if s.storage == nil {
			return mcpui.ErrorResult("Restore from GCS is only available in GCS backup mode."), ConfigOutput{}, nil
		}
		st, err := s.storage.RestoreBackup(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		settingsRev := s.settingsRev.Add(1)
		s.storageChangedAtSettingsRev.Store(settingsRev)
		s.notifyBoardChanged(ctx)
		settings, err := s.repo.GetSettings(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		workspaces, err := s.repo.DiscoverWorkspaces(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workspaces == nil {
			workspaces = []domain.DiscoveredWorkspace{}
		}
		workflows, err := s.repo.ListWorkflows(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workflows == nil {
			workflows = []domain.Workflow{}
		}
		tags, err := s.repo.ListTags(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if tags == nil {
			tags = []domain.TagDef{}
		}
		prompts, err := s.repo.ListPrompts(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Restored Tabby state from gs://%s/%s (board revision %d).", st.Bucket, st.Prefix, b.Revision),
			ConfigOutput{
				OK:               true,
				Storage:          &st,
				Settings:         &settings,
				SettingsRevision: settingsRev,
				Board:            &b,
				Workspaces:       &workspaces,
				Workflows:        &workflows,
				Tags:             &tags,
				Prompts:          &prompts,
			},
		)

	case "create_column":
		if in.Column == nil {
			return mcpui.ErrorResult("column is required for create_column."), ConfigOutput{}, nil
		}
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if b.IsLocked() {
			return mcpui.ErrorResult("Board layout is locked. Unlock the board (tabby_config update with locked: false) before creating columns."), ConfigOutput{}, nil
		}
		col := *in.Column
		if col.State == "" {
			col.State = domain.ColumnStatePlay
		}
		pos := len(b.Columns)
		if in.ColumnPosition != nil && *in.ColumnPosition >= 0 && *in.ColumnPosition < len(b.Columns) {
			pos = *in.ColumnPosition
		}
		nextCols := make([]domain.Column, 0, len(b.Columns)+1)
		nextCols = append(nextCols, b.Columns[:pos]...)
		nextCols = append(nextCols, col)
		nextCols = append(nextCols, b.Columns[pos:]...)
		if err := domain.ValidateColumns(nextCols); err != nil {
			return mcpui.ErrorResult("Invalid column: %v.", err), ConfigOutput{}, nil
		}
		b.Columns = nextCols
		savedBoard, err := s.repo.SaveBoard(ctx, b)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		return mcpui.StructuredResult(
			fmt.Sprintf("Created column %q (%s) at position %d (board revision %d).", col.Label, col.ID, pos, savedBoard.Revision),
			ConfigOutput{OK: true, Board: &savedBoard},
		)

	case "reorder_columns":
		if len(in.ColumnIDs) == 0 {
			return mcpui.ErrorResult("column_ids is required for reorder_columns."), ConfigOutput{}, nil
		}
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if b.IsLocked() {
			return mcpui.ErrorResult("Board layout is locked. Unlock the board (tabby_config update with locked: false) before reordering columns."), ConfigOutput{}, nil
		}
		if len(in.ColumnIDs) != len(b.Columns) {
			return mcpui.ErrorResult("column_ids must contain all %d existing column IDs (got %d).", len(b.Columns), len(in.ColumnIDs)), ConfigOutput{}, nil
		}
		byID := make(map[string]domain.Column, len(b.Columns))
		for _, c := range b.Columns {
			byID[c.ID] = c
		}
		seen := make(map[string]bool, len(in.ColumnIDs))
		nextCols := make([]domain.Column, 0, len(b.Columns))
		for _, rawID := range in.ColumnIDs {
			id := strings.TrimSpace(rawID)
			col, ok := byID[id]
			if !ok {
				return mcpui.ErrorResult("Unknown column ID %q in column_ids.", rawID), ConfigOutput{}, nil
			}
			if seen[id] {
				return mcpui.ErrorResult("Duplicate column ID %q in column_ids.", id), ConfigOutput{}, nil
			}
			seen[id] = true
			nextCols = append(nextCols, col)
		}
		b.Columns = nextCols
		savedBoard, err := s.repo.SaveBoard(ctx, b)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		return mcpui.StructuredResult(
			fmt.Sprintf("Reordered %d columns (board revision %d).", len(nextCols), savedBoard.Revision),
			ConfigOutput{OK: true, Board: &savedBoard},
		)

	case "list_workflows":
		workflows, err := s.repo.ListWorkflows(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workflows == nil {
			workflows = []domain.Workflow{}
		}
		return mcpui.StructuredResult(
			formatWorkflowsListText(workflows),
			ConfigOutput{OK: true, Workflows: &workflows},
		)

	case "save_workflow":
		saved, err := s.repo.SaveWorkflow(ctx, domain.Workflow{
			Name:  in.WorkflowName,
			Title: in.WorkflowTitle,
			Body:  in.WorkflowBody,
		})
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		workflows, err := s.repo.ListWorkflows(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workflows == nil {
			workflows = []domain.Workflow{}
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Saved workflow %q (board revision %d).", saved.Name, b.Revision),
			ConfigOutput{
				OK:        true,
				Board:     &b,
				Workflow:  &saved,
				Workflows: &workflows,
			},
		)

	case "delete_workflow":
		if err := s.repo.DeleteWorkflow(ctx, in.WorkflowName); err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		workflows, err := s.repo.ListWorkflows(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if workflows == nil {
			workflows = []domain.Workflow{}
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Deleted workflow %q (board revision %d).", strings.ToLower(strings.TrimSpace(in.WorkflowName)), b.Revision),
			ConfigOutput{
				OK:        true,
				Board:     &b,
				Workflows: &workflows,
			},
		)

	case "list_tags":
		tags, err := s.repo.ListTags(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if tags == nil {
			tags = []domain.TagDef{}
		}
		return mcpui.StructuredResult(
			formatTagsListText(tags),
			ConfigOutput{OK: true, Tags: &tags},
		)

	case "save_tag":
		saved, err := s.repo.SaveTag(ctx, domain.TagDef{
			Name:         in.TagName,
			Color:        in.TagColor,
			Background:   in.TagBackground,
			Description:  in.TagDescription,
			SkipGitGates: in.TagSkipGitGates,
		})
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		tags, err := s.repo.ListTags(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if tags == nil {
			tags = []domain.TagDef{}
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Saved tag %q (board revision %d).", saved.Name, b.Revision),
			ConfigOutput{
				OK:    true,
				Board: &b,
				Tag:   &saved,
				Tags:  &tags,
			},
		)

	case "delete_tag":
		if err := s.repo.DeleteTag(ctx, in.TagName); err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		tags, err := s.repo.ListTags(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		if tags == nil {
			tags = []domain.TagDef{}
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Deleted tag %q (board revision %d).", strings.ToLower(strings.TrimSpace(in.TagName)), b.Revision),
			ConfigOutput{
				OK:    true,
				Board: &b,
				Tags:  &tags,
			},
		)

	case "list_prompts":
		prompts, err := s.repo.ListPrompts(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		return mcpui.StructuredResult(
			formatPromptsListText(prompts),
			ConfigOutput{OK: true, Prompts: &prompts},
		)

	case "save_prompt":
		saved, err := s.repo.SavePrompt(ctx, domain.Prompt{
			Name: in.PromptName,
			Body: in.PromptBody,
		}, in.PromptPreviousName)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		prompts, err := s.repo.ListPrompts(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Saved prompt %q (board revision %d).", saved.Name, b.Revision),
			ConfigOutput{
				OK:      true,
				Board:   &b,
				Prompt:  &saved,
				Prompts: &prompts,
			},
		)

	case "delete_prompt":
		if err := s.repo.DeletePrompt(ctx, in.PromptName); err != nil {
			return toolErr[ConfigOutput](err)
		}
		s.notifyBoardChanged(ctx)
		b, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		prompts, err := s.repo.ListPrompts(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Deleted prompt %q (board revision %d).", strings.TrimSpace(in.PromptName), b.Revision),
			ConfigOutput{
				OK:      true,
				Board:   &b,
				Prompts: &prompts,
			},
		)

	case "health":
		workspaces, err := s.repo.DiscoverWorkspaces(ctx)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		ws := ""
		if len(workspaces) > 0 {
			ws = workspaces[0].Path
		}
		health := HealthStatus{Backend: s.backend.Name(), Healthy: true}
		if err := s.backend.HealthCheck(ctx, ws); err != nil {
			health.Healthy = false
			health.Message = err.Error()
		} else if len(workspaces) == 0 {
			health.Message = fmt.Sprintf("Backend %s is ready (no git workspaces discovered under workspace_roots yet).", s.backend.Name())
		} else {
			health.Message = fmt.Sprintf("Backend %s is healthy (%d workspace(s) discovered).", s.backend.Name(), len(workspaces))
		}
		storageStatus := s.storageStatus()
		reloadRecommended := s.reloadRecommended()
		msg := health.Message
		if reloadRecommended {
			msg += " Update ready — reload plugin when idle."
		}
		return mcpui.StructuredResult(msg, ConfigOutput{
			OK:                true,
			Storage:           &storageStatus,
			ReloadRecommended: reloadRecommended,
			Health:            &health,
		})

	case "gc_blobs":
		grace := store.DefaultBlobGCGraceWindow
		if in.GraceWindowSec != nil {
			if *in.GraceWindowSec < 0 {
				return mcpui.ErrorResult("grace_window_sec must be non-negative."), ConfigOutput{}, nil
			}
			grace = time.Duration(*in.GraceWindowSec) * time.Second
		}
		res, err := s.repo.SweepOrphanBlobs(ctx, grace)
		if err != nil {
			return toolErr[ConfigOutput](err)
		}
		var summary string
		if res.DeletedBlobs == 0 {
			summary = fmt.Sprintf("Blob cleanup complete: scanned %d blob(s) (%d referenced, %d within grace window); no orphaned blobs deleted.",
				res.ScannedBlobs, res.ReferencedBlobs, res.GraceSkipped)
		} else {
			summary = fmt.Sprintf("Blob cleanup complete: deleted %d orphaned blob(s), reclaiming %d bytes (%d referenced, %d within grace window).",
				res.DeletedBlobs, res.ReclaimedBytes, res.ReferencedBlobs, res.GraceSkipped)
		}
		return mcpui.StructuredResult(summary, ConfigOutput{OK: true, BlobGC: &res})

	default:
		return mcpui.ErrorResult("Invalid action %q: use get, update, health, backup_now, restore_backup, gc_blobs, create_column, reorder_columns, list_workflows, save_workflow, delete_workflow, list_tags, save_tag, delete_tag, list_prompts, save_prompt, or delete_prompt.", in.Action), ConfigOutput{}, nil
	}
}

func columnsTopologyChanged(prev, next []domain.Column) bool {
	if len(prev) != len(next) {
		return true
	}
	for i := range prev {
		if prev[i].ID != next[i].ID {
			return true
		}
	}
	return false
}

func withExplicitBoardLock(b domain.Board) domain.Board {
	if b.Locked == nil {
		locked := b.IsLocked()
		b.Locked = &locked
	}
	return b
}

func applyColumnPatch(cols []domain.Column, patch *ColumnPatch) ([]domain.Column, error) {
	if patch == nil {
		return cols, nil
	}
	id := strings.TrimSpace(patch.ID)
	if id == "" {
		return nil, fmt.Errorf("column_patch.id is required")
	}
	idx := -1
	for i := range cols {
		if cols[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("unknown column ID %q in column_patch", id)
	}
	next := append([]domain.Column(nil), cols...)
	col := next[idx]
	if len(col.Gates) > 0 {
		col.Gates = append([]domain.GateCmd(nil), col.Gates...)
	}
	if patch.Label != nil {
		col.Label = *patch.Label
	}
	if patch.Mode != nil {
		col.Mode = domain.ColumnMode(strings.TrimSpace(string(*patch.Mode)))
	}
	if patch.State != nil {
		st := domain.ColumnState(strings.TrimSpace(string(*patch.State)))
		if st == "" {
			return nil, fmt.Errorf("column %q state cannot be empty; use play, paused, or stopped", col.ID)
		}
		col.State = st
	}
	if patch.MarksDone != nil {
		col.MarksDone = *patch.MarksDone
	}
	if patch.RequiresApproval != nil {
		col.RequiresApproval = *patch.RequiresApproval
	}
	if patch.Workflow != nil {
		col.Workflow = strings.TrimSpace(*patch.Workflow)
	}
	if patch.Prompt != nil {
		col.Prompt = *patch.Prompt
	}
	if patch.Model != nil {
		col.Model = strings.TrimSpace(*patch.Model)
	}
	if patch.RequireDiff != nil {
		col.RequireDiff = *patch.RequireDiff
	}
	if patch.RequireCleanGit != nil {
		col.RequireCleanGit = *patch.RequireCleanGit
	}
	if patch.AutoMerge != nil {
		col.AutoMerge = *patch.AutoMerge
	}
	if patch.Gates != nil {
		if len(*patch.Gates) == 0 {
			col.Gates = nil
		} else {
			col.Gates = append([]domain.GateCmd(nil), (*patch.Gates)...)
		}
	}
	if patch.MaxRetries != nil {
		col.MaxRetries = *patch.MaxRetries
	}
	if patch.MaxParallel != nil {
		col.MaxParallel = *patch.MaxParallel
	}
	if patch.IdleTimeoutSec != nil {
		col.IdleTimeoutSec = *patch.IdleTimeoutSec
	}
	if patch.HardTimeoutSec != nil {
		col.HardTimeoutSec = *patch.HardTimeoutSec
	}
	if patch.RejectTo != nil {
		col.RejectTo = strings.TrimSpace(*patch.RejectTo)
	}
	next[idx] = col
	if err := domain.ValidateColumns(next); err != nil {
		return nil, err
	}
	return next, nil
}
