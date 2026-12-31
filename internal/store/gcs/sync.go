// SPDX-License-Identifier: Apache-2.0

package gcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"gopkg.in/yaml.v3"
)

// isEmptyStarterLocal reports whether dataDir either has no board.yaml or holds
// only an untouched empty starter board (revision <= 1, no cards, no custom
// workflows/tags/prompts, and no configured workspace roots or default model).
// Used by BackupStore auto-restore so switching a fresh local Tabby install to
// an existing GCS backup restores it instead of overwriting it with an empty board.
func isEmptyStarterLocal(dataDir string) bool {
	boardPath := filepath.Join(dataDir, "board.yaml")
	raw, err := os.ReadFile(boardPath)
	if err != nil {
		return os.IsNotExist(err)
	}
	var b domain.Board
	if err := yaml.Unmarshal(raw, &b); err != nil {
		return false
	}
	if b.Revision > 1 || b.NextCardNum > 0 || len(b.WorkspaceRoots) > 0 || strings.TrimSpace(b.DefaultModel) != "" {
		return false
	}
	for _, top := range []string{"workflows.yaml", "tags.yaml", "prompts.yaml"} {
		if _, err := os.Stat(filepath.Join(dataDir, top)); err == nil {
			return false
		}
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "cards"))
	if err != nil && !os.IsNotExist(err) {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			return false
		}
	}
	return true
}

// seedRemoteFromRepo populates a brand-new RemoteStore from src using GCS
// ifGenerationMatch=0 preconditions. If another machine initializes the remote
// board concurrently, ErrPreconditionFailed is treated as success so the caller
// joins the existing shared remote board without overwriting it.
func seedRemoteFromRepo(ctx context.Context, src store.Repository, dst *RemoteStore) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := src.GetBoard(ctx)
	if err != nil {
		return fmt.Errorf("read local board for remote seed: %w", err)
	}
	active, err := src.ListFullCards(ctx)
	if err != nil {
		return fmt.Errorf("read active cards for remote seed: %w", err)
	}
	archived, err := src.ListArchivedFullCards(ctx)
	if err != nil {
		return fmt.Errorf("read archived cards for remote seed: %w", err)
	}
	workflows, err := src.ListWorkflows(ctx)
	if err != nil {
		return fmt.Errorf("read workflows for remote seed: %w", err)
	}
	tags, err := src.ListTags(ctx)
	if err != nil {
		return fmt.Errorf("read tags for remote seed: %w", err)
	}
	prompts, err := src.ListPrompts(ctx)
	if err != nil {
		return fmt.Errorf("read prompts for remote seed: %w", err)
	}

	cardsMap := make(map[string]domain.Card, len(active)+len(archived))
	blobIDs := make(map[string]struct{})
	collectBlobs := func(c domain.Card) {
		for _, m := range c.Media {
			if m.BlobID != "" {
				blobIDs[m.BlobID] = struct{}{}
			}
		}
		for _, ev := range c.Events {
			for _, m := range ev.Media {
				if m.BlobID != "" {
					blobIDs[m.BlobID] = struct{}{}
				}
			}
		}
	}
	for _, c := range active {
		cardsMap[c.ID] = c
		collectBlobs(c)
	}
	for _, c := range archived {
		cardsMap[c.ID] = c
		collectBlobs(c)
	}

	// Upload referenced blobs idempotently with ifGenerationMatch=0.
	for blobID := range blobIDs {
		if err := validateBlobID(blobID); err != nil {
			continue
		}
		ref, err := src.StatBlob(ctx, blobID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("stat local blob %s: %w", blobID, err)
		}
		rc, mimeType, err := src.OpenBlob(ctx, blobID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("open local blob %s: %w", blobID, err)
		}
		_, putErr := dst.obj.PutStream(ctx, dst.blobDataObject(blobID), mimeType, rc, ref.SizeBytes, int64Ptr(0))
		_ = rc.Close()
		if putErr != nil && !errors.Is(putErr, ErrPreconditionFailed) {
			return fmt.Errorf("upload seed blob %s: %w", blobID, putErr)
		}
		metaBytes, err := json.Marshal(ref)
		if err != nil {
			return err
		}
		if _, err := dst.obj.Put(ctx, dst.blobMetaObject(blobID), "application/json", metaBytes, int64Ptr(0)); err != nil && !errors.Is(err, ErrPreconditionFailed) {
			return fmt.Errorf("upload seed blob metadata %s: %w", blobID, err)
		}
	}

	// Upload per-card run details idempotently with ifGenerationMatch=0.
	for cardID := range cardsMap {
		detail, err := src.GetRunDetail(ctx, cardID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("read run detail %s: %w", cardID, err)
		}
		raw, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		if _, err := dst.obj.Put(ctx, dst.runDetailObject(cardID), "application/json", raw, int64Ptr(0)); err != nil && !errors.Is(err, ErrPreconditionFailed) {
			return fmt.Errorf("upload seed run detail %s: %w", cardID, err)
		}
	}

	st := boardState{
		Board:     b,
		Cards:     cardsMap,
		Workflows: &workflows,
		Tags:      &tags,
		Prompts:   prompts,
	}
	if st.Board.ColumnOrder == nil {
		st.Board.ColumnOrder = map[string][]string{}
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("marshal seed state: %w", err)
	}
	_, err = dst.obj.Put(ctx, dst.stateObject(), "application/json", raw, int64Ptr(0))
	if err != nil && !errors.Is(err, ErrPreconditionFailed) {
		return fmt.Errorf("seed remote state: %w", err)
	}
	return nil
}

func serializeLocalCard(c domain.Card) ([]byte, error) {
	fm, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fm)
	buf.WriteString("---\n")
	if desc := strings.TrimSpace(c.Description); desc != "" {
		buf.WriteByte('\n')
		buf.WriteString(desc)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// exportRemoteToLocal snapshots the active RemoteStore board state (board, cards,
// events, workflows, tags, prompts, run details, and referenced blobs) into a
// staging directory and commits it atomically into dataDir so switching from
// Remote back to Local (or Backup) never reverts to stale pre-switch local files.
func exportRemoteToLocal(ctx context.Context, remote *RemoteStore, dataDir string) error {
	absData, err := domain.ExpandAbsPath(dataDir)
	if err != nil {
		return fmt.Errorf("resolve dataDir: %w", err)
	}
	st, _, err := remote.loadState(ctx)
	if err != nil {
		return fmt.Errorf("load remote state for local export: %w", err)
	}

	parentDir := filepath.Dir(absData)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".tabby-remote-export-*")
	if err != nil {
		return fmt.Errorf("create export staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	for _, sub := range []string{"cards", "blobs", "runs"} {
		if err := os.MkdirAll(filepath.Join(stageDir, sub), 0o755); err != nil {
			return fmt.Errorf("create staged %s directory: %w", sub, err)
		}
	}

	stagedTop := make(map[string]bool)
	boardBytes, err := yaml.Marshal(st.Board)
	if err != nil {
		return fmt.Errorf("marshal board.yaml: %w", err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "board.yaml"), boardBytes, 0o644); err != nil {
		return err
	}
	stagedTop["board.yaml"] = true

	if st.Workflows != nil {
		wf := make([]domain.Workflow, len(*st.Workflows))
		copy(wf, *st.Workflows)
		store.SortWorkflows(wf)
		raw, err := yaml.Marshal(wf)
		if err != nil {
			return fmt.Errorf("marshal workflows.yaml: %w", err)
		}
		if err := os.WriteFile(filepath.Join(stageDir, "workflows.yaml"), raw, 0o644); err != nil {
			return err
		}
		stagedTop["workflows.yaml"] = true
	}

	if st.Tags != nil {
		tags := make([]domain.TagDef, len(*st.Tags))
		copy(tags, *st.Tags)
		store.SortTags(tags)
		raw, err := yaml.Marshal(tags)
		if err != nil {
			return fmt.Errorf("marshal tags.yaml: %w", err)
		}
		if err := os.WriteFile(filepath.Join(stageDir, "tags.yaml"), raw, 0o644); err != nil {
			return err
		}
		stagedTop["tags.yaml"] = true
	}

	if len(st.Prompts) > 0 {
		prompts := make([]domain.Prompt, len(st.Prompts))
		copy(prompts, st.Prompts)
		store.SortPrompts(prompts)
		raw, err := yaml.Marshal(prompts)
		if err != nil {
			return fmt.Errorf("marshal prompts.yaml: %w", err)
		}
		if err := os.WriteFile(filepath.Join(stageDir, "prompts.yaml"), raw, 0o644); err != nil {
			return err
		}
		stagedTop["prompts.yaml"] = true
	}

	blobIDs := make(map[string]struct{})
	for cardID, c := range st.Cards {
		if !domain.IsSafePathSegment(cardID) {
			continue
		}
		mdBytes, err := serializeLocalCard(c)
		if err != nil {
			return fmt.Errorf("serialize card %s: %w", cardID, err)
		}
		if err := os.WriteFile(filepath.Join(stageDir, "cards", cardID+".md"), mdBytes, 0o644); err != nil {
			return err
		}
		if len(c.Events) > 0 {
			var evBuf bytes.Buffer
			for _, ev := range c.Events {
				line, err := json.Marshal(ev)
				if err != nil {
					return fmt.Errorf("marshal event on %s: %w", cardID, err)
				}
				evBuf.Write(line)
				evBuf.WriteByte('\n')
			}
			if err := os.WriteFile(filepath.Join(stageDir, "cards", cardID+".events.jsonl"), evBuf.Bytes(), 0o644); err != nil {
				return err
			}
		}
		for _, m := range c.Media {
			if m.BlobID != "" {
				blobIDs[m.BlobID] = struct{}{}
			}
		}
		for _, ev := range c.Events {
			for _, m := range ev.Media {
				if m.BlobID != "" {
					blobIDs[m.BlobID] = struct{}{}
				}
			}
		}
		detail, err := remote.GetRunDetail(ctx, cardID)
		if err == nil {
			raw, mErr := json.Marshal(detail)
			if mErr != nil {
				return mErr
			}
			if err := os.WriteFile(filepath.Join(stageDir, "runs", cardID+".json"), raw, 0o644); err != nil {
				return err
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("download run detail %s: %w", cardID, err)
		}
	}

	for blobID := range blobIDs {
		if err := validateBlobID(blobID); err != nil {
			continue
		}
		ref, err := remote.StatBlob(ctx, blobID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("stat remote blob %s: %w", blobID, err)
		}
		metaBytes, err := json.Marshal(ref)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stageDir, "blobs", blobID+".json"), metaBytes, 0o644); err != nil {
			return err
		}
		rc, err := remote.obj.OpenRange(ctx, remote.blobDataObject(blobID), 0)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("download remote blob %s: %w", blobID, err)
		}
		dstFile, err := os.OpenFile(filepath.Join(stageDir, "blobs", blobID), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(dstFile, rc)
		closeErr := dstFile.Close()
		_ = rc.Close()
		if copyErr != nil {
			return fmt.Errorf("write local blob %s: %w", blobID, copyErr)
		}
		if closeErr != nil {
			return closeErr
		}
	}

	return commitStagedLocalState(absData, stageDir, func(name string) bool {
		return stagedTop[name]
	}, nil)
}

// commitStagedLocalState atomically swaps staged subdirectories (cards, runs, blobs)
// and top-level YAML files from stageDir into absData. If afterSwap is non-nil, it
// runs before finalizing; any error rolls back all committed renames.
func commitStagedLocalState(absData, stageDir string, hasTopFile func(name string) bool, afterSwap func() error) error {
	if err := os.MkdirAll(absData, 0o755); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	var rollbacks []func()
	rollback := func() {
		for i := len(rollbacks) - 1; i >= 0; i-- {
			rollbacks[i]()
		}
	}
	for _, sub := range []string{"cards", "runs", "blobs"} {
		dest := filepath.Join(absData, sub)
		src := filepath.Join(stageDir, sub)
		backupOld := filepath.Join(stageDir, "old-"+sub)
		hadOld := false
		if _, statErr := os.Stat(dest); statErr == nil {
			if err := os.Rename(dest, backupOld); err != nil {
				rollback()
				return fmt.Errorf("stage swap of %s: %w", sub, err)
			}
			hadOld = true
		}
		if err := os.Rename(src, dest); err != nil {
			if hadOld {
				_ = os.Rename(backupOld, dest)
			}
			rollback()
			return fmt.Errorf("commit %s directory: %w", sub, err)
		}
		rollbacks = append(rollbacks, func() {
			_ = os.Rename(dest, src)
			if hadOld {
				_ = os.Rename(backupOld, dest)
			}
		})
	}
	for _, top := range []string{"board.yaml", "workflows.yaml", "tags.yaml", "prompts.yaml"} {
		dest := filepath.Join(absData, top)
		backupOld := filepath.Join(stageDir, "old-file-"+top)
		hadOld := false
		if _, statErr := os.Stat(dest); statErr == nil {
			if err := os.Rename(dest, backupOld); err != nil {
				rollback()
				return fmt.Errorf("stage swap of %s: %w", top, err)
			}
			hadOld = true
		}
		if hasTopFile(top) {
			src := filepath.Join(stageDir, top)
			if err := os.Rename(src, dest); err != nil {
				if hadOld {
					_ = os.Rename(backupOld, dest)
				}
				rollback()
				return fmt.Errorf("commit %s: %w", top, err)
			}
			rollbacks = append(rollbacks, func() {
				_ = os.Rename(dest, src)
				if hadOld {
					_ = os.Rename(backupOld, dest)
				}
			})
		} else if hadOld {
			rollbacks = append(rollbacks, func() {
				_ = os.Rename(backupOld, dest)
			})
		}
	}
	if afterSwap != nil {
		if err := afterSwap(); err != nil {
			rollback()
			return err
		}
	}
	return nil
}
