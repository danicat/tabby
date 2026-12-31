// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) handleCard(ctx context.Context, _ *sdkmcp.CallToolRequest, in CardInput) (*sdkmcp.CallToolResult, CardOutput, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	author, err := parseAuthor(in.Author, domain.AuthorAgent)
	if err != nil {
		return toolErr[CardOutput](err)
	}

	cardIDs := append([]string(nil), in.CardIDs...)
	if cid := strings.TrimSpace(in.CardID); cid != "" {
		cardIDs = append([]string{cid}, cardIDs...)
	}

	switch action {
	case "create":
		title, desc := "", ""
		if in.Title != nil {
			title = *in.Title
		}
		if in.Description != nil {
			desc = *in.Description
		}
		var tags []string
		if in.Tags != nil {
			tags = *in.Tags
		}
		var deps []string
		if in.DependsOn != nil {
			deps = *in.DependsOn
		}
		created, err := s.repo.CreateCard(ctx, domain.CreateCard{
			Title:       title,
			Description: desc,
			Column:      in.Column,
			Position:    in.Position,
			Environment: in.Environment,
			Tags:        tags,
			DependsOn:   deps,
			Paired:      in.Paired != nil && *in.Paired,
			Author:      author,
			Approved:    in.Approved,
		})
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, created.ID)
		sum := cardSummary(created)
		return mcpui.StructuredResult(
			fmt.Sprintf("Created card %s (%s) in %q.", created.ID, created.Title, created.Column),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	case "update":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required to update a card."), CardOutput{}, nil
		}
		updated, err := s.repo.UpdateCard(ctx, domain.UpdateCard{
			ID:            cardID,
			BaseRevision:  in.BaseRevision,
			Title:         in.Title,
			Description:   in.Description,
			Environment:   in.Environment,
			Tags:          in.Tags,
			DependsOn:     in.DependsOn,
			Paired:        in.Paired,
			Author:        author,
			OverrideLease: in.OverrideLease,
		})
		if err != nil {
			return toolErr[CardOutput](err)
		}
		if in.OverrideLease && in.Paired != nil && *in.Paired && updated.ActiveRun != nil {
			if err := s.stopCardRun(ctx, updated.ID); err != nil {
				return toolErr[CardOutput](err)
			}
			if refreshed, err := s.repo.GetCard(ctx, updated.ID); err == nil {
				updated = refreshed
			}
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, updated.ID)
		sum := cardSummary(updated)
		return mcpui.StructuredResult(
			fmt.Sprintf("Updated card %s (revision %d).", updated.ID, updated.Revision),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	case "move":
		ids := domain.DedupeStrings(cardIDs)
		if len(ids) == 0 {
			return mcpui.ErrorResult("Provide card_id or card_ids to move."), CardOutput{}, nil
		}
		col := strings.TrimSpace(in.Column)
		if col == "" {
			return mcpui.ErrorResult("column is required for move."), CardOutput{}, nil
		}
		var moveMedia []domain.MediaRef
		for _, id := range domain.DedupeStrings(in.MediaBlobIDs) {
			ref, err := s.repo.StatBlob(ctx, id)
			if err != nil {
				return toolErr[CardOutput](err)
			}
			moveMedia = append(moveMedia, ref)
		}
		moved, err := s.repo.MoveCards(ctx, domain.MoveCards{
			CardIDs:       ids,
			ToColumn:      col,
			Position:      in.Position,
			Author:        author,
			Reason:        in.Reason,
			Media:         moveMedia,
			Approved:      in.Approved,
			OverrideLease: in.OverrideLease,
		})
		if err != nil {
			return toolErr[CardOutput](err)
		}
		if in.OverrideLease {
			for _, c := range moved {
				if err := s.stopCardRun(ctx, c.ID); err != nil {
					return toolErr[CardOutput](err)
				}
			}
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, ids...)
		sums := make([]domain.CardSummary, 0, len(moved))
		for _, c := range moved {
			sums = append(sums, cardSummary(c))
		}
		out := CardOutput{OK: true, Revision: rev, Cards: sums}
		if len(sums) == 1 {
			c := sums[0]
			out.Card = &c
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Moved %d card(s) to %q.", len(moved), col),
			out,
		)

	case "reorder":
		col := strings.TrimSpace(in.Column)
		if col == "" || len(in.CardIDs) == 0 {
			return mcpui.ErrorResult("reorder requires column and card_ids."), CardOutput{}, nil
		}
		if err := s.repo.ReorderColumn(ctx, col, in.CardIDs); err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, in.CardIDs...)
		return mcpui.StructuredResult(
			fmt.Sprintf("Reordered %d card(s) in %q.", len(in.CardIDs), col),
			CardOutput{OK: true, Revision: rev},
		)

	case "archive":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required to archive a card."), CardOutput{}, nil
		}
		archivedCard, err := s.repo.ArchiveCard(ctx, cardID, domain.ArchiveOutcome(in.Outcome), in.Reason, author)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, cardID)
		sum := cardSummary(archivedCard)
		return mcpui.StructuredResult(
			fmt.Sprintf("Archived card %s as %s.", cardID, archivedCard.ArchiveOutcome),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	case "unarchive":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required to unarchive a card."), CardOutput{}, nil
		}
		restored, err := s.repo.UnarchiveCard(ctx, cardID, in.Column, author)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, cardID)
		sum := cardSummary(restored)
		return mcpui.StructuredResult(
			fmt.Sprintf("Restored card %s to %q.", cardID, restored.Column),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	case "archive_column":
		col := strings.TrimSpace(in.Column)
		if col == "" {
			return mcpui.ErrorResult("column is required for archive_column."), CardOutput{}, nil
		}
		archivedCount, err := s.repo.ArchiveColumn(ctx, col, author)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		if archivedCount > 0 {
			s.notifyBoardChanged(ctx)
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Archived %d card(s) from column %q.", archivedCount, col),
			CardOutput{OK: true, Revision: rev, Archived: &archivedCount},
		)

	case "delete":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required to delete a card."), CardOutput{}, nil
		}
		if author == domain.AuthorAgent && !in.Approved {
			return mcpui.ErrorResult("Deleting card %s is permanent: ask the human for approval and re-run with approved: true.", cardID), CardOutput{}, nil
		}
		if err := s.repo.DeleteCard(ctx, cardID); err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, cardID)
		return mcpui.StructuredResult(
			fmt.Sprintf("Deleted card %s.", cardID),
			CardOutput{OK: true, Revision: rev},
		)

	case "clear_column":
		col := strings.TrimSpace(in.Column)
		if col == "" {
			return mcpui.ErrorResult("column is required for clear_column."), CardOutput{}, nil
		}
		if author == domain.AuthorAgent && !in.Approved {
			return mcpui.ErrorResult("Clearing column %q permanently deletes its cards: ask the human for approval and re-run with approved: true.", col), CardOutput{}, nil
		}
		cleared, err := s.repo.ClearColumn(ctx, col)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		if cleared > 0 {
			s.notifyBoardChanged(ctx)
		}
		return mcpui.StructuredResult(
			fmt.Sprintf("Cleared %d card(s) from column %q.", cleared, col),
			CardOutput{OK: true, Revision: rev, Cleared: &cleared},
		)

	case "remove_media":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required for remove_media."), CardOutput{}, nil
		}
		blobIDs := domain.DedupeStrings(in.MediaBlobIDs)
		if len(blobIDs) == 0 {
			return mcpui.ErrorResult("media_blob_ids is required for remove_media."), CardOutput{}, nil
		}
		if author == domain.AuthorAgent && !in.Approved {
			return mcpui.ErrorResult("Removing attachments from card %s is permanent: ask the human for approval and re-run with approved: true.", cardID), CardOutput{}, nil
		}
		updated, removedCount, err := s.repo.RemoveCardMedia(ctx, cardID, blobIDs, author, in.OverrideLease)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, cardID)
		sum := cardSummary(updated)
		return mcpui.StructuredResult(
			fmt.Sprintf("Removed %d attachment(s) from card %s.", removedCount, cardID),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	case "cancel_run":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required for cancel_run."), CardOutput{}, nil
		}
		if err := s.stopCardRun(ctx, cardID); err != nil {
			return toolErr[CardOutput](err)
		}
		card, err := s.repo.GetCard(ctx, cardID)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, cardID)
		sum := cardSummary(card)
		return mcpui.StructuredResult(
			fmt.Sprintf("Canceled active run on card %s.", cardID),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	case "retry_run":
		cardID := strings.TrimSpace(in.CardID)
		if cardID == "" {
			return mcpui.ErrorResult("card_id is required for retry_run."), CardOutput{}, nil
		}
		card, err := s.repo.GetCard(ctx, cardID)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		board, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		escalatedTarget := domain.EscalatedRetryTarget(board, card)
		targetColID := strings.TrimSpace(in.Column)
		if targetColID == "" {
			if escalatedTarget != nil {
				targetColID = escalatedTarget.ID
			}
		} else if targetColID != card.Column && (escalatedTarget == nil || targetColID != escalatedTarget.ID) {
			if escalatedTarget != nil {
				return mcpui.ErrorResult(
					"retry_run only allows %q (in-place) or %q (escalated reject_to); use action \"move\" to move card %s to %q.",
					card.Column, escalatedTarget.ID, cardID, targetColID,
				), CardOutput{}, nil
			}
			return mcpui.ErrorResult(
				"retry_run only allows %q (in-place) for card %s; use action \"move\" to move it to %q.",
				card.Column, cardID, targetColID,
			), CardOutput{}, nil
		}
		if card.ActiveRun != nil {
			if err := s.stopCardRun(ctx, cardID); err != nil {
				return toolErr[CardOutput](err)
			}
		}
		body := strings.TrimSpace(in.Reason)
		if targetColID != "" && targetColID != card.Column {
			if body == "" {
				label := targetColID
				if escalatedTarget != nil && escalatedTarget.Label != "" {
					label = escalatedTarget.Label
				}
				body = fmt.Sprintf("Sent back to %s to apply fixes and reset retries.", label)
			}
			moved, err := s.repo.MoveCards(ctx, domain.MoveCards{
				CardIDs:       []string{cardID},
				ToColumn:      targetColID,
				Author:        author,
				Reason:        body,
				Approved:      true,
				OverrideLease: true,
				ResetBounces:  true,
			})
			if err != nil {
				return toolErr[CardOutput](err)
			}
			refreshed := moved[0]
			rev, _ := s.repo.Revision(ctx)
			s.notifyBoardChanged(ctx, cardID)
			sum := cardSummary(refreshed)
			return mcpui.StructuredResult(
				fmt.Sprintf("Sent card %s back to %q and reset retries.", cardID, refreshed.Column),
				CardOutput{OK: true, Revision: rev, Card: &sum},
			)
		}
		if body == "" {
			body = "Retry requested."
		}
		if _, err := s.repo.AppendEvent(ctx, cardID, domain.Event{
			Author:  author,
			Kind:    "bounces_reset",
			FromCol: card.Column,
			Body:    body,
		}); err != nil {
			return toolErr[CardOutput](err)
		}
		refreshed, err := s.repo.GetCard(ctx, cardID)
		if err != nil {
			return toolErr[CardOutput](err)
		}
		rev, _ := s.repo.Revision(ctx)
		s.notifyBoardChanged(ctx, cardID)
		sum := cardSummary(refreshed)
		return mcpui.StructuredResult(
			fmt.Sprintf("Queued card %s for retry in %q.", cardID, refreshed.Column),
			CardOutput{OK: true, Revision: rev, Card: &sum},
		)

	default:
		return mcpui.ErrorResult("Invalid action %q: use create, update, move, reorder, archive, unarchive, archive_column, delete, clear_column, remove_media, cancel_run, or retry_run.", in.Action), CardOutput{}, nil
	}
}

func (s *Server) stopCardRun(ctx context.Context, cardID string) error {
	if s.orch != nil {
		return s.orch.CancelRun(ctx, cardID)
	}
	card, err := s.repo.GetCard(ctx, cardID)
	if err != nil {
		return err
	}
	if card.ActiveRun != nil {
		_, err = s.repo.ReleaseClaim(ctx, cardID, card.ActiveRun.RunID)
		return err
	}
	return nil
}

func (s *Server) handleNote(ctx context.Context, _ *sdkmcp.CallToolRequest, in NoteInput) (*sdkmcp.CallToolResult, NoteOutput, error) {
	cardID := strings.TrimSpace(in.CardID)
	if cardID == "" {
		return mcpui.ErrorResult("card_id is required."), NoteOutput{}, nil
	}
	author, err := parseAuthor(in.Author, domain.AuthorAgent)
	if err != nil {
		return toolErr[NoteOutput](err)
	}
	body := strings.TrimSpace(in.Body)
	mediaRaw := strings.TrimSpace(in.MediaBase64)
	mediaPath := strings.TrimSpace(in.MediaPath)
	blobIDs := domain.DedupeStrings(in.MediaBlobIDs)
	if body == "" && mediaRaw == "" && mediaPath == "" && len(blobIDs) == 0 {
		return mcpui.ErrorResult("Provide body, media_base64, media_path, or media_blob_ids."), NoteOutput{}, nil
	}
	// Verify card exists before writing any blob so failed calls never leave orphan media.
	card, err := s.repo.GetCard(ctx, cardID)
	if err != nil {
		return toolErr[NoteOutput](err)
	}

	var existing []domain.MediaRef
	for i := len(card.Events) - 1; i >= 0; i-- {
		existing = append(existing, card.Events[i].Media...)
	}
	existing = append(existing, card.Media...)

	var media []domain.MediaRef
	var normNotes []string
	for _, id := range blobIDs {
		ref, err := s.repo.StatBlob(ctx, id)
		if err != nil {
			return toolErr[NoteOutput](err)
		}
		media = append(media, ref)
	}
	if mediaRaw != "" {
		if idx := strings.Index(mediaRaw, ";base64,"); idx >= 0 && strings.HasPrefix(mediaRaw, "data:") {
			mediaRaw = mediaRaw[idx+len(";base64,"):]
		}
		if base64.StdEncoding.DecodedLen(len(mediaRaw)) > maxInlineMediaBytes+2 {
			return mcpui.ErrorResult("media_base64 exceeds the 5 MiB inline limit; pass media_path for larger local files, or pass media_blob_ids for uploaded blobs."), NoteOutput{}, nil
		}
		decoded, err := base64.StdEncoding.DecodeString(mediaRaw)
		if err != nil {
			return mcpui.ErrorResult("Invalid media_base64 encoding: %v", err), NoteOutput{}, nil
		}
		if len(decoded) > maxInlineMediaBytes {
			return mcpui.ErrorResult("media_base64 (%d bytes) exceeds the 5 MiB inline limit; pass media_path for larger local files, or pass media_blob_ids for uploaded blobs.", len(decoded)), NoteOutput{}, nil
		}
		mediaName, note := domain.ResolveCanonicalAttachmentName(in.MediaName, existing)
		if note != "" {
			normNotes = append(normNotes, note)
		}
		ref, err := s.repo.PutBlob(ctx, mediaName, bytes.NewReader(decoded))
		if err != nil {
			return toolErr[NoteOutput](err)
		}
		media = append(media, ref)
		existing = append([]domain.MediaRef{ref}, existing...)
	}
	if mediaPath != "" {
		board, err := s.repo.GetBoard(ctx)
		if err != nil {
			return toolErr[NoteOutput](err)
		}
		var allowedRoots []string
		for _, r := range board.WorkspaceRoots {
			trimmed := strings.TrimSpace(r)
			if trimmed == "" {
				continue
			}
			exp, err := domain.ExpandAbsPath(trimmed)
			if err != nil || exp == "" {
				continue
			}
			cleaned := filepath.Clean(exp)
			if isFilesystemRoot(cleaned) {
				continue
			}
			if realRoot, err := filepath.EvalSymlinks(cleaned); err == nil && isFilesystemRoot(filepath.Clean(realRoot)) {
				continue
			}
			allowedRoots = append(allowedRoots, cleaned)
		}
		allowedRoots = domain.DedupeStrings(allowedRoots)
		if len(allowedRoots) == 0 {
			return mcpui.ErrorResult("media_path %q is not allowed: no valid workspace_roots are configured.", mediaPath), NoteOutput{}, nil
		}

		target := mediaPath
		if !filepath.IsAbs(target) && !strings.HasPrefix(target, "~") {
			if ws := card.EnvPath(); ws != "" {
				target = filepath.Join(ws, target)
			}
		}
		absTarget, err := domain.ExpandAbsPath(target)
		if err != nil {
			return mcpui.ErrorResult("Cannot resolve media_path %q: %v.", mediaPath, err), NoteOutput{}, nil
		}
		if err := pathguard.EnsureConfined(allowedRoots, absTarget); err != nil {
			return mcpui.ErrorResult("media_path %q is outside allowed workspace boundaries.", mediaPath), NoteOutput{}, nil
		}

		info, err := os.Stat(absTarget)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return mcpui.ErrorResult("media_path %q does not exist. Check the file path and try again.", mediaPath), NoteOutput{}, nil
			}
			return mcpui.ErrorResult("Cannot inspect media_path %q: %v.", mediaPath, err), NoteOutput{}, nil
		}
		if info.IsDir() {
			return mcpui.ErrorResult("media_path %q is a directory, not a file. Pass the path to a file.", mediaPath), NoteOutput{}, nil
		}
		if !info.Mode().IsRegular() {
			return mcpui.ErrorResult("media_path %q is not a regular file. Pass the path to a local file.", mediaPath), NoteOutput{}, nil
		}
		if info.Size() == 0 {
			return mcpui.ErrorResult("media_path %q is empty (0 bytes). Provide a non-empty file.", mediaPath), NoteOutput{}, nil
		}

		realTarget, err := filepath.EvalSymlinks(absTarget)
		if err != nil {
			return mcpui.ErrorResult("Cannot inspect media_path %q: %v.", mediaPath, err), NoteOutput{}, nil
		}
		if err := pathguard.EnsureConfined(allowedRoots, realTarget); err != nil {
			return mcpui.ErrorResult("media_path %q is outside allowed workspace boundaries.", mediaPath), NoteOutput{}, nil
		}

		f, err := os.Open(realTarget)
		if err != nil {
			return mcpui.ErrorResult("Cannot open media_path %q: %v.", mediaPath, err), NoteOutput{}, nil
		}
		fileName := strings.TrimSpace(in.MediaName)
		if fileName == "" {
			fileName = filepath.Base(mediaPath)
		}
		fileName, note := domain.ResolveCanonicalAttachmentName(fileName, existing)
		if note != "" {
			normNotes = append(normNotes, note)
		}
		ref, putErr := s.repo.PutBlob(ctx, fileName, f)
		_ = f.Close()
		if putErr != nil {
			return toolErr[NoteOutput](putErr)
		}
		media = append(media, ref)
	}

	ev, err := s.repo.AppendEvent(ctx, cardID, domain.Event{
		Author: author,
		Kind:   "commented",
		Body:   body,
		Media:  media,
		RunURI: strings.TrimSpace(in.RunURI),
	})
	if err != nil {
		return toolErr[NoteOutput](err)
	}
	rev, _ := s.repo.Revision(ctx)
	s.notifyBoardChanged(ctx, cardID)
	summary := fmt.Sprintf("Added note to card %s.", cardID)
	if len(normNotes) > 0 {
		summary += " " + strings.Join(normNotes, " ")
	}
	return mcpui.StructuredResult(
		summary,
		NoteOutput{OK: true, Revision: rev, Event: ev},
	)
}

func isFilesystemRoot(cleanPath string) bool {
	return cleanPath == "" || filepath.Dir(cleanPath) == cleanPath
}
