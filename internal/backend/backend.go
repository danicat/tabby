// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

type (
	GateCmd        = domain.GateCmd
	GateResult     = domain.GateResult
	FactStrip      = domain.FactStrip
	VerdictOutcome string
)

const (
	VerdictAdvance VerdictOutcome = "advance"
	VerdictReject  VerdictOutcome = "reject"
	VerdictBlocked VerdictOutcome = "blocked"
)

type StageVerdict struct {
	Outcome     VerdictOutcome `json:"outcome"`
	Summary     string         `json:"summary"`
	ChecksRun   []string       `json:"checks_run,omitempty"`
	Attachments []string       `json:"attachments,omitempty"`
}

// WorkerMCPConfig describes an authenticated HTTP MCP server injected into a worker run.
type WorkerMCPConfig struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	BearerToken string `json:"bearer_token"`
}

type RunSpec struct {
	CardID      string             `json:"card_id"`
	ColumnID    string             `json:"column_id"`
	Environment domain.Environment `json:"environment"`
	BranchName  string             `json:"branch_name,omitempty"`
	Model       string             `json:"model,omitempty"`
	Prompt      string             `json:"prompt"`
	Gates       []GateCmd          `json:"gates,omitempty"`
	IdleTimeout time.Duration      `json:"idle_timeout,omitempty"`
	HardTimeout time.Duration      `json:"hard_timeout,omitempty"`
	WorkerMCP   *WorkerMCPConfig   `json:"-"`
}

// ValidateVerdict normalizes and validates a StageVerdict, failing closed on
// unknown outcomes or an empty plain-English summary.
func ValidateVerdict(v StageVerdict) (StageVerdict, error) {
	switch v.Outcome {
	case VerdictAdvance, VerdictReject, VerdictBlocked:
	default:
		return StageVerdict{}, fmt.Errorf("invalid stage verdict outcome %q: must be advance, reject, or blocked", v.Outcome)
	}
	if v.Summary = strings.TrimSpace(v.Summary); v.Summary == "" {
		return StageVerdict{}, errors.New("stage verdict requires a non-empty plain-English summary")
	}
	v.Attachments = domain.DedupeStrings(v.Attachments)
	return v, nil
}

// CappedBuffer is a thread-safe io.Writer that retains at most limit trailing bytes.
type CappedBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

// NewCappedBuffer constructs a CappedBuffer retaining up to limit trailing bytes.
func NewCappedBuffer(limit int) *CappedBuffer {
	return &CappedBuffer{limit: limit}
}

func (c *CappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limit <= 0 {
		return len(p), nil
	}
	c.buf = append(c.buf, p...)
	if len(c.buf) > c.limit {
		c.buf = append([]byte(nil), c.buf[len(c.buf)-c.limit:]...)
	}
	return len(p), nil
}

func (c *CappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return string(c.buf)
}

type RunEvent struct {
	RunID     string    `json:"run_id"`
	Kind      string    `json:"kind"` // started | heartbeat | log | gate | finished
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
}

type RunResult struct {
	RunID       string
	RunURI      string
	Verdict     StageVerdict
	GateResults []GateResult
	HeadSHA     string
	DiffStat    string
	EnvError    bool
	Err         error
}

type RunHandle interface {
	ID() string
	Events() <-chan RunEvent
	Wait() RunResult
}

type Backend interface {
	Name() string
	HealthCheck(ctx context.Context, workspace string) error
	Start(ctx context.Context, spec RunSpec) (RunHandle, error)
	Cancel(ctx context.Context, runID string) error
	Probe(ctx context.Context, runID string) (alive bool, err error)
}
