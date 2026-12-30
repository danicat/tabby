// SPDX-License-Identifier: Apache-2.0

package backend_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
)

type stubHandle struct{ id string }

func (h stubHandle) ID() string                      { return h.id }
func (h stubHandle) Events() <-chan backend.RunEvent { return nil }
func (h stubHandle) Wait() backend.RunResult {
	return backend.RunResult{
		RunID:   h.id,
		Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "ok"},
	}
}

type stubBackend struct{}

func (stubBackend) Name() string                              { return "stub" }
func (stubBackend) HealthCheck(context.Context, string) error { return nil }
func (stubBackend) Start(context.Context, backend.RunSpec) (backend.RunHandle, error) {
	return stubHandle{"r1"}, nil
}
func (stubBackend) Cancel(context.Context, string) error        { return nil }
func (stubBackend) Probe(context.Context, string) (bool, error) { return false, nil }

func TestBackendContractAndSharedDomainTypes(t *testing.T) {
	var b backend.Backend = stubBackend{}
	workspace := t.TempDir()
	if err := b.HealthCheck(context.Background(), workspace); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	h, err := b.Start(context.Background(), backend.RunSpec{
		CardID:      "T-0001",
		ColumnID:    "verify",
		Environment: domain.Environment{Path: workspace, Mode: domain.EnvModeWorktree},
		Gates:       []domain.GateCmd{{Name: "test", Command: "go test ./...", Timeout: time.Minute}},
		IdleTimeout: 3 * time.Minute,
		HardTimeout: 15 * time.Minute,
	})
	if err != nil || h.ID() != "r1" || h.Wait().Verdict.Outcome != backend.VerdictAdvance {
		t.Fatalf("unexpected handle result: %v %v", h, err)
	}
	if reflect.TypeFor[backend.GateCmd]() != reflect.TypeFor[domain.GateCmd]() {
		t.Fatal("backend.GateCmd must alias domain.GateCmd")
	}
	if _, err := backend.ValidateVerdict(backend.StageVerdict{Outcome: "invalid", Summary: "x"}); err == nil {
		t.Fatal("expected invalid outcome rejection")
	}
	if _, err := backend.ValidateVerdict(backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "  "}); err == nil {
		t.Fatal("expected empty summary rejection")
	}
	buf := backend.NewCappedBuffer(4)
	_, _ = buf.Write([]byte("abcdef"))
	if got := buf.String(); got != "cdef" {
		t.Fatalf("CappedBuffer got %q, want cdef", got)
	}
}
