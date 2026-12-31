// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestResolvedVersionMatchesPluginJSONAndAllowsOverride(t *testing.T) {
	raw, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatalf("read plugin.json: %v", err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse plugin.json: %v", err)
	}
	if manifest.Version == "" {
		t.Fatal("plugin.json version is empty")
	}

	orig := version
	t.Cleanup(func() { version = orig })

	version = ""
	if got := resolvedVersion(); got != manifest.Version {
		t.Fatalf("resolvedVersion() = %q, want %q from embedded plugin.json", got, manifest.Version)
	}

	version = "9.9.9-custom"
	if got := resolvedVersion(); got != "9.9.9-custom" {
		t.Fatalf("resolvedVersion() with ldflags override = %q, want %q", got, "9.9.9-custom")
	}
}

func TestRunVersionFlags(t *testing.T) {
	want := "tabby " + resolvedVersion() + "\n"
	for _, args := range [][]string{
		{"--version"},
		{"-version"},
		{"--version", "--data-dir", t.TempDir()},
	} {
		var stdout, stderr bytes.Buffer
		if err := run(t.Context(), args, &stdout, &stderr); err != nil {
			t.Fatalf("run(%v) returned error: %v (stderr: %s)", args, err, stderr.String())
		}
		if stdout.String() != want {
			t.Fatalf("run(%v) stdout = %q, want %q", args, stdout.String(), want)
		}
	}
}

func TestResolveDataDir(t *testing.T) {
	defaultDir := filepath.Join(t.TempDir(), "default-tabby")
	pluginDir := filepath.Join(t.TempDir(), "host-plugin-data")
	customDir := filepath.Join(t.TempDir(), "custom-data")
	envDir := filepath.Join(t.TempDir(), "env-data")

	t.Run("explicit_data_dir_wins", func(t *testing.T) {
		got, err := resolveDataDir(customDir, true, envDir, pluginDir, defaultDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != customDir {
			t.Fatalf("resolveDataDir = %q, want %q", got, customDir)
		}
	})

	t.Run("launcher_forwards_PLUGIN_DATA_as_data_dir", func(t *testing.T) {
		got, err := resolveDataDir(pluginDir, true, "", pluginDir, defaultDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != pluginDir {
			t.Fatalf("resolveDataDir = %q, want %q", got, pluginDir)
		}
	})

	t.Run("env_TABBY_DATA_DIR_overrides_PLUGIN_DATA_when_flag_unset", func(t *testing.T) {
		got, err := resolveDataDir("", false, envDir, pluginDir, defaultDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != envDir {
			t.Fatalf("resolveDataDir = %q, want %q", got, envDir)
		}
	})

	t.Run("env_PLUGIN_DATA_used_when_flag_and_TABBY_DATA_DIR_unset", func(t *testing.T) {
		got, err := resolveDataDir("", false, "", pluginDir, defaultDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != pluginDir {
			t.Fatalf("resolveDataDir = %q, want %q", got, pluginDir)
		}
	})

	t.Run("unexpanded_PLUGIN_DATA_placeholder_falls_back_to_default", func(t *testing.T) {
		got, err := resolveDataDir("", false, "", "${PLUGIN_DATA}", defaultDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != defaultDir {
			t.Fatalf("resolveDataDir = %q, want %q", got, defaultDir)
		}
	})

	t.Run("explicit_empty_data_dir_fails_fast", func(t *testing.T) {
		if _, err := resolveDataDir("   ", true, envDir, pluginDir, defaultDir); err == nil {
			t.Fatal("expected error for empty --data-dir")
		}
	})
}

func TestRunHTTPModeAndGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	dataDir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{
			"--data-dir", dataDir,
			"--http", addr,
		}, &stdout, &stderr)
	}()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "main-test", Version: "1.0.0"}, nil)
	var sess *sdkmcp.ClientSession
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: "http://" + addr}, nil)
		if err == nil {
			sess = s
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if sess == nil {
		cancel()
		t.Fatalf("timed out connecting to Streamable HTTP server (stderr: %s)", stderr.String())
	}

	if initRes := sess.InitializeResult(); initRes == nil || initRes.ServerInfo == nil || initRes.ServerInfo.Version != resolvedVersion() {
		t.Fatalf("expected MCP ServerInfo.Version=%q, got %+v", resolvedVersion(), initRes)
	}

	// Verify settings.json, leader.lock, and board.yaml all live in the single dataDir.
	res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "tabby_config",
		Arguments: map[string]any{"action": "update", "theme": "dark"},
	})
	if err != nil || res.IsError {
		t.Fatalf("tabby_config update failed: err=%v res=%+v", err, res)
	}
	for _, name := range []string{"settings.json", "leader.lock", "board.yaml"} {
		if _, err := os.Stat(filepath.Join(dataDir, name)); err != nil {
			t.Fatalf("expected %s in dataDir: %v", name, err)
		}
	}
	_ = sess.Close()

	// Graceful shutdown on context cancel must wait for orchestrator and return nil.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error on graceful shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for graceful shutdown")
	}
}

func TestRunRejectsEmptyDataDir(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{"--data-dir", "   ", "--disable-orchestrator"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "data-dir") {
		t.Fatalf("expected empty data-dir error, got %v", err)
	}
}

func TestValidateHTTPListenAddr(t *testing.T) {
	for _, addr := range []string{
		"127.0.0.1:8080",
		"127.0.0.1:0",
		"[::1]:8080",
		"localhost:8080",
		"LOCALHOST:8080",
	} {
		if err := validateHTTPListenAddr(addr, false, ""); err != nil {
			t.Errorf("validateHTTPListenAddr(%q, false, \"\") unexpected error: %v", addr, err)
		}
	}

	for _, addr := range []string{
		":8080",
		"0.0.0.0:8080",
		"[::]:8080",
		"192.168.1.10:8080",
		"example.com:8080",
		"not-a-hostport",
	} {
		if err := validateHTTPListenAddr(addr, false, ""); err == nil {
			t.Errorf("validateHTTPListenAddr(%q, false, \"\") = nil, want error", addr)
		}
		if err := validateHTTPListenAddr(addr, false, "secret-token"); err == nil {
			t.Errorf("validateHTTPListenAddr(%q, false, token) = nil, want error", addr)
		}
	}

	if err := validateHTTPListenAddr("0.0.0.0:8080", true, ""); err == nil {
		t.Error("expected non-loopback without TABBY_HTTP_TOKEN to be rejected")
	}
	if err := validateHTTPListenAddr("0.0.0.0:8080", true, "secret-token"); err != nil {
		t.Errorf("expected non-loopback with opt-in and token to succeed, got: %v", err)
	}
}

func TestRunRejectsNonLoopbackHTTPByDefault(t *testing.T) {
	t.Setenv("TABBY_HTTP_ALLOW_NON_LOOPBACK", "")
	t.Setenv("TABBY_HTTP_TOKEN", "")
	for _, addr := range []string{"0.0.0.0:8080", ":8080", "[::]:8080"} {
		var stdout, stderr bytes.Buffer
		err := run(t.Context(), []string{
			"--data-dir", t.TempDir(),
			"--disable-orchestrator",
			"--http", addr,
		}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "non-loopback") {
			t.Fatalf("run(--http %s) = %v, want non-loopback error", addr, err)
		}
	}

	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{
		"--data-dir", t.TempDir(),
		"--disable-orchestrator",
		"--http", "0.0.0.0:8080",
		"--http-allow-non-loopback",
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "TABBY_HTTP_TOKEN") {
		t.Fatalf("run(--http 0.0.0.0:8080 --http-allow-non-loopback without token) = %v, want TABBY_HTTP_TOKEN error", err)
	}
}

func TestWrapHTTPHandlerAuthAndCrossOriginProtection(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("no_token_allows_non_browser_and_blocks_cross_origin", func(t *testing.T) {
		h := wrapHTTPHandler(okHandler, "")

		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("legitimate POST status = %d, want %d", rec.Code, http.StatusOK)
		}

		evilOriginReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", nil)
		evilOriginReq.Header.Set("Origin", "https://evil.example")
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, evilOriginReq)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-origin Origin POST status = %d, want %d", rec.Code, http.StatusForbidden)
		}

		crossSiteReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", nil)
		crossSiteReq.Header.Set("Sec-Fetch-Site", "cross-site")
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, crossSiteReq)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-site Sec-Fetch-Site POST status = %d, want %d", rec.Code, http.StatusForbidden)
		}
	})

	t.Run("bearer_token_required_when_configured", func(t *testing.T) {
		h := wrapHTTPHandler(okHandler, "s3cr3t-token")

		for _, authHeader := range []string{
			"",
			"Basic dXNlcjpwYXNz",
			"Bearer",
			"Bearer ",
			"Bearer wrong-token",
			"Bearer  s3cr3t-token",
		} {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", nil)
			if authHeader != "" {
				req.Header.Set("Authorization", authHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("POST with Authorization=%q status = %d, want %d", authHeader, rec.Code, http.StatusUnauthorized)
			}
			if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") {
				t.Fatalf("expected WWW-Authenticate Bearer header, got %q", got)
			}
		}

		for _, authHeader := range []string{"Bearer s3cr3t-token", "bearer s3cr3t-token"} {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", nil)
			req.Header.Set("Authorization", authHeader)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST with valid Authorization=%q status = %d, want %d", authHeader, rec.Code, http.StatusOK)
			}
		}

		// Even with a valid bearer token, cross-origin browser requests are rejected.
		evilReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/", nil)
		evilReq.Header.Set("Authorization", "Bearer s3cr3t-token")
		evilReq.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, evilReq)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("authenticated cross-origin POST status = %d, want %d", rec.Code, http.StatusForbidden)
		}
	})
}


func TestOpenRepositoryLocalDefaultAndGCSFlagValidation(t *testing.T) {
	ctx := t.Context()

	// Zero-config default uses local filesystem storage.
	dir := t.TempDir()
	repo, err := openRepository(ctx, storageOptions{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
	})
	if err != nil {
		t.Fatalf("default openRepository failed: %v", err)
	}
	if rev, err := repo.Revision(ctx); err != nil || rev != 1 {
		t.Fatalf("default local repo Revision = %d, err=%v", rev, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "board.yaml")); err != nil {
		t.Fatalf("expected local board.yaml in zero-config default: %v", err)
	}

	// Missing bucket fails fast for backup and remote modes.
	for _, mode := range []string{"backup", "remote"} {
		if _, err := openRepository(ctx, storageOptions{
			Mode:         mode,
			DataDir:      t.TempDir(),
			SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
		}); err == nil || !strings.Contains(err.Error(), "gcs-bucket") {
			t.Fatalf("openRepository(mode=%s without bucket) = %v, want gcs-bucket error", mode, err)
		}
	}

	// Invalid storage mode fails fast.
	if _, err := openRepository(ctx, storageOptions{
		Mode:         "firestore",
		DataDir:      t.TempDir(),
		SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
	}); err == nil || !strings.Contains(err.Error(), "invalid storage-mode") {
		t.Fatalf("openRepository(invalid mode) = %v, want invalid storage-mode error", err)
	}

	// --gcs-restore outside backup mode must fail fast instead of being silently ignored.
	for _, mode := range []string{"", "local", "remote"} {
		if _, err := openRepository(ctx, storageOptions{
			Mode:         mode,
			DataDir:      t.TempDir(),
			SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
			GCSBucket:    "my-bucket",
			GCSRestore:   true,
		}); err == nil || !strings.Contains(err.Error(), "--gcs-restore") {
			t.Fatalf("openRepository(mode=%q, GCSRestore=true) = %v, want --gcs-restore error", mode, err)
		}
	}
}
