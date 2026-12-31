// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

// DefaultBlobGCGraceWindow protects in-flight uploads (such as staged UI
// uploads or notes created shortly after PutBlob) from premature deletion.
const DefaultBlobGCGraceWindow = 15 * time.Minute

var (
	ErrNotFound         = errors.New("not found")
	ErrAlreadyExists    = errors.New("already exists")
	ErrRevisionConflict = errors.New("revision conflict")
	ErrLeaseActive      = errors.New("card has an active run lease")
	ErrLeaseMismatch    = errors.New("run lease does not match")
	ErrApprovalRequired = errors.New("explicit approval required")
	ErrInvalidInput     = errors.New("invalid input")
)

// Repository is the persistence boundary for Tabby board data.
type Repository interface {
	Revision(ctx context.Context) (uint64, error)
	GetSettings(ctx context.Context) (domain.Settings, error)
	SaveSettings(ctx context.Context, s domain.Settings) error

	GetBoard(ctx context.Context) (domain.Board, error)
	SaveBoard(ctx context.Context, b domain.Board) (domain.Board, error)

	ListWorkflows(ctx context.Context) ([]domain.Workflow, error)
	SaveWorkflow(ctx context.Context, w domain.Workflow) (domain.Workflow, error)
	DeleteWorkflow(ctx context.Context, name string) error

	ListTags(ctx context.Context) ([]domain.TagDef, error)
	SaveTag(ctx context.Context, t domain.TagDef) (domain.TagDef, error)
	DeleteTag(ctx context.Context, name string) error

	ListPrompts(ctx context.Context) ([]domain.Prompt, error)
	SavePrompt(ctx context.Context, p domain.Prompt, previousName string) (domain.Prompt, error)
	DeletePrompt(ctx context.Context, name string) error

	ListCards(ctx context.Context, f domain.CardFilter) ([]domain.CardSummary, error)
	ListFullCards(ctx context.Context) ([]domain.Card, error)
	ListArchivedFullCards(ctx context.Context) ([]domain.Card, error)
	GetCard(ctx context.Context, cardID string) (domain.Card, error)
	CreateCard(ctx context.Context, in domain.CreateCard) (domain.Card, error)
	UpdateCard(ctx context.Context, in domain.UpdateCard) (domain.Card, error)
	MoveCards(ctx context.Context, in domain.MoveCards) ([]domain.Card, error)
	ReorderColumn(ctx context.Context, colID string, cardIDs []string) error
	ArchiveCard(ctx context.Context, cardID string, outcome domain.ArchiveOutcome, reason string, author domain.Author) (domain.Card, error)
	UnarchiveCard(ctx context.Context, cardID, toColumn string, author domain.Author) (domain.Card, error)
	ArchiveColumn(ctx context.Context, colID string, author domain.Author) (int, error)
	DeleteCard(ctx context.Context, cardID string) error
	ClearColumn(ctx context.Context, colID string) (int, error)
	RemoveCardMedia(ctx context.Context, cardID string, blobIDs []string, author domain.Author, overrideLease bool) (domain.Card, int, error)
	AppendEvent(ctx context.Context, cardID string, ev domain.Event) (domain.Event, error)

	ClaimCard(ctx context.Context, cardID string, lease domain.RunLease) (domain.Card, error)
	SetLeaseBackendRunID(ctx context.Context, cardID, leaseRunID, backendRunID string) error
	ReleaseClaim(ctx context.Context, cardID, runID string) (domain.Card, error)

	SaveRunDetail(ctx context.Context, detail domain.RunDetail) error
	GetRunDetail(ctx context.Context, cardID string) (domain.RunDetail, error)

	PutBlob(ctx context.Context, fileName string, r io.Reader) (domain.MediaRef, error)
	StatBlob(ctx context.Context, blobID string) (domain.MediaRef, error)
	OpenBlob(ctx context.Context, blobID string) (io.ReadSeekCloser, string, error)
	SweepOrphanBlobs(ctx context.Context, graceWindow time.Duration) (domain.BlobGCResult, error)

	DiscoverWorkspaces(ctx context.Context) ([]domain.DiscoveredWorkspace, error)
}

// LocalBlobPathResolver is an optional interface implemented by repositories
// backed by a local filesystem blob directory.
type LocalBlobPathResolver interface {
	LocalBlobPath(blobID string) (string, bool)
}
