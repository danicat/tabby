// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBinaryTrackerFreshStaleAndMissingStat(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "tabby")
	if err := os.WriteFile(binPath, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	baseTime := time.Now().UTC().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(binPath, baseTime, baseTime); err != nil {
		t.Fatal(err)
	}

	tracker := newBinaryTracker(func() (string, error) { return binPath, nil }, os.Stat, false)
	if tracker == nil {
		t.Fatal("expected non-nil binary tracker")
	}

	// Fresh state: mtime unchanged.
	if tracker.ReloadRecommended() {
		t.Fatal("expected ReloadRecommended=false for fresh binary")
	}

	// Stale state: rebuilt binary replaced on disk with newer mtime.
	tmpNew := filepath.Join(dir, "tabby.new")
	if err := os.WriteFile(tmpNew, []byte("v2-rebuilt"), 0o755); err != nil {
		t.Fatal(err)
	}
	newerTime := baseTime.Add(5 * time.Second)
	if err := os.Chtimes(tmpNew, newerTime, newerTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpNew, binPath); err != nil {
		t.Fatal(err)
	}
	if !tracker.ReloadRecommended() {
		t.Fatal("expected ReloadRecommended=true after binary replaced with newer mtime")
	}

	// Missing-stat state after startup: file removed -> graceful no-op (false).
	if err := os.Remove(binPath); err != nil {
		t.Fatal(err)
	}
	if tracker.ReloadRecommended() {
		t.Fatal("expected ReloadRecommended=false when binary cannot be stat'd")
	}
}

func TestBinaryTrackerMissingExecutableOrStartupStat(t *testing.T) {
	// Executable lookup fails.
	if tr := newBinaryTracker(func() (string, error) { return "", errors.New("boom") }, os.Stat, false); tr != nil {
		t.Fatalf("expected nil tracker on exec error, got %+v", tr)
	}

	// Missing file at startup.
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	tr := newBinaryTracker(func() (string, error) { return missing, nil }, os.Stat, false)
	if tr != nil {
		t.Fatalf("expected nil tracker when startup stat fails, got %+v", tr)
	}
	if tr.ReloadRecommended() {
		t.Fatal("expected nil tracker ReloadRecommended() to return false")
	}
}

func TestBinaryTrackerSkipsTempAndTestBinaries(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "go test binary", path: "/Users/dev/project/mcp.test", want: true},
		{name: "windows test binary", path: "C:\\project\\mcp.test.exe", want: true},
		{name: "go-build cache path", path: "/var/cache/go-build12345/b001/tabby", want: true},
		{name: "os temp dir binary", path: filepath.Join(os.TempDir(), "tabby-tmp"), want: true},
		{name: "real plugin binary", path: "/Users/dev/projects/tabby/bin/tabby", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTempOrTestBinary(tc.path); got != tc.want {
				t.Fatalf("isTempOrTestBinary(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}

	// Default tracker inside `go test` must gracefully no-op.
	if newDefaultBinaryTracker().ReloadRecommended() {
		t.Fatal("expected default binary tracker to be a no-op under go test")
	}
}

func TestServerExposesReloadRecommendedAcrossStateEndpoints(t *testing.T) {
	srv, _ := newUploadTestServer(t)
	ctx := t.Context()

	dir := t.TempDir()
	binPath := filepath.Join(dir, "tabby")
	if err := os.WriteFile(binPath, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	baseTime := time.Now().UTC().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(binPath, baseTime, baseTime); err != nil {
		t.Fatal(err)
	}
	srv.binTracker = newBinaryTracker(func() (string, error) { return binPath, nil }, os.Stat, false)

	// Fresh state across open_tabby, app_sync, tabby_query, and tabby_config.
	_, openOut, err := srv.handleOpenTabby(ctx, nil, OpenTabbyInput{})
	if err != nil || openOut.ReloadRecommended {
		t.Fatalf("expected fresh open_tabby reload_recommended=false, got err=%v out=%+v", err, openOut.ReloadRecommended)
	}
	_, syncOut, err := srv.handleAppSync(ctx, nil, AppSyncInput{})
	if err != nil || syncOut.ReloadRecommended {
		t.Fatalf("expected fresh app_sync reload_recommended=false, got err=%v out=%+v", err, syncOut.ReloadRecommended)
	}
	_, queryOut, err := srv.handleQuery(ctx, nil, QueryInput{View: "board"})
	if err != nil || queryOut.ReloadRecommended {
		t.Fatalf("expected fresh tabby_query reload_recommended=false, got err=%v out=%+v", err, queryOut.ReloadRecommended)
	}
	_, cfgOut, err := srv.handleConfig(ctx, nil, ConfigInput{Action: "get"})
	if err != nil || cfgOut.ReloadRecommended {
		t.Fatalf("expected fresh tabby_config get reload_recommended=false, got err=%v out=%+v", err, cfgOut.ReloadRecommended)
	}
	_, healthOut, err := srv.handleConfig(ctx, nil, ConfigInput{Action: "health"})
	if err != nil || healthOut.ReloadRecommended {
		t.Fatalf("expected fresh tabby_config health reload_recommended=false, got err=%v out=%+v", err, healthOut.ReloadRecommended)
	}

	// Touch binary with newer mtime -> stale state across all endpoints.
	newerTime := baseTime.Add(5 * time.Second)
	if err := os.Chtimes(binPath, newerTime, newerTime); err != nil {
		t.Fatal(err)
	}
	_, openOut, err = srv.handleOpenTabby(ctx, nil, OpenTabbyInput{})
	if err != nil || !openOut.ReloadRecommended {
		t.Fatalf("expected stale open_tabby reload_recommended=true, got err=%v out=%+v", err, openOut.ReloadRecommended)
	}
	_, syncOut, err = srv.handleAppSync(ctx, nil, AppSyncInput{
		SinceRevision:         openOut.Revision,
		SinceSettingsRevision: openOut.SettingsRevision,
	})
	if err != nil || !syncOut.ReloadRecommended {
		t.Fatalf("expected stale app_sync reload_recommended=true even when board unchanged, got err=%v out=%+v", err, syncOut.ReloadRecommended)
	}
	_, queryOut, err = srv.handleQuery(ctx, nil, QueryInput{View: "board"})
	if err != nil || !queryOut.ReloadRecommended {
		t.Fatalf("expected stale tabby_query reload_recommended=true, got err=%v out=%+v", err, queryOut.ReloadRecommended)
	}
	_, cfgOut, err = srv.handleConfig(ctx, nil, ConfigInput{Action: "get"})
	if err != nil || !cfgOut.ReloadRecommended {
		t.Fatalf("expected stale tabby_config get reload_recommended=true, got err=%v out=%+v", err, cfgOut.ReloadRecommended)
	}
	_, healthOut, err = srv.handleConfig(ctx, nil, ConfigInput{Action: "health"})
	if err != nil || !healthOut.ReloadRecommended {
		t.Fatalf("expected stale tabby_config health reload_recommended=true, got err=%v out=%+v", err, healthOut.ReloadRecommended)
	}

	// Remove binary -> missing-stat falls back cleanly to false.
	if err := os.Remove(binPath); err != nil {
		t.Fatal(err)
	}
	_, syncOut, err = srv.handleAppSync(ctx, nil, AppSyncInput{})
	if err != nil || syncOut.ReloadRecommended {
		t.Fatalf("expected missing-stat app_sync reload_recommended=false, got err=%v out=%+v", err, syncOut.ReloadRecommended)
	}
}
