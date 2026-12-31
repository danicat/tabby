// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	localbackend "github.com/danicat/tabby/internal/backend/local"
	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	"github.com/danicat/tabby/internal/runtime"
	"github.com/danicat/tabby/internal/store"
	gcsstore "github.com/danicat/tabby/internal/store/gcs"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed ui/dist/app.html
var appHTML []byte

//go:embed plugin.json
var pluginManifest []byte

// version can be overridden at build time with -ldflags "-X main.version=...".
// When empty, resolvedVersion reads the version field from the embedded plugin.json.
var version string

var (
	manifestVersionOnce sync.Once
	manifestVersion     string
)

func resolvedVersion() string {
	if v := strings.TrimSpace(version); v != "" {
		return v
	}
	manifestVersionOnce.Do(func() {
		var m struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(pluginManifest, &m); err == nil {
			manifestVersion = strings.TrimSpace(m.Version)
		}
	})
	if manifestVersion != "" {
		return manifestVersion
	}
	return "dev"
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "tabby: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tabby", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "Print Tabby version and exit")
	dataDir := fs.String("data-dir", "", "Tabby data directory (board.yaml, cards, blobs, settings.json, worktrees)")
	httpAddr := fs.String("http", os.Getenv("TABBY_HTTP_ADDR"), "Listen address for Streamable HTTP MCP transport (empty uses stdio; loopback only by default)")
	httpAllowNonLoopback := fs.Bool("http-allow-non-loopback", isTruthy(os.Getenv("TABBY_HTTP_ALLOW_NON_LOOPBACK")), "Allow Streamable HTTP MCP transport to bind non-loopback addresses (requires TABBY_HTTP_TOKEN)")
	disableOrch := fs.Bool("disable-orchestrator", isTruthy(os.Getenv("TABBY_DISABLE_ORCHESTRATOR")), "Disable the embedded background orchestrator")
	storageMode := fs.String("storage-mode", os.Getenv("TABBY_STORAGE_MODE"), "Board storage backend: local (default), backup (local + GCS mirror), or remote (GCS)")
	gcsBucket := fs.String("gcs-bucket", os.Getenv("TABBY_GCS_BUCKET"), "Google Cloud Storage bucket name (required for backup and remote storage modes)")
	gcsPrefix := fs.String("gcs-prefix", os.Getenv("TABBY_GCS_PREFIX"), "Google Cloud Storage object prefix (default: tabby)")
	gcsEndpoint := fs.String("gcs-endpoint", os.Getenv("TABBY_GCS_ENDPOINT"), "Optional custom GCS API endpoint (defaults to STORAGE_EMULATOR_HOST or Google Cloud Storage)")
	gcsRestore := fs.Bool("gcs-restore", false, "Restore local state from Google Cloud Storage before opening in backup mode")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ver := resolvedVersion()
	if *showVersion {
		_, err := fmt.Fprintf(stdout, "tabby %s\n", ver)
		return err
	}

	trimmedHTTPAddr := strings.TrimSpace(*httpAddr)
	httpToken := strings.TrimSpace(os.Getenv("TABBY_HTTP_TOKEN"))
	if trimmedHTTPAddr != "" {
		if err := validateHTTPListenAddr(trimmedHTTPAddr, *httpAllowNonLoopback, httpToken); err != nil {
			return err
		}
	}

	var dataDirSet bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "data-dir" {
			dataDirSet = true
		}
	})

	resolvedDir, err := resolveDataDir(
		*dataDir, dataDirSet,
		os.Getenv("TABBY_DATA_DIR"),
		os.Getenv("PLUGIN_DATA"),
		defaultDataDir(),
	)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(resolvedDir, 0o755); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}

	mgr, err := openRepository(ctx, storageOptions{
		Mode:         *storageMode,
		DataDir:      resolvedDir,
		SettingsPath: filepath.Join(resolvedDir, "settings.json"),
		GCSBucket:    *gcsBucket,
		GCSPrefix:    *gcsPrefix,
		GCSEndpoint:  *gcsEndpoint,
		GCSRestore:   *gcsRestore,
	})
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = mgr.Close() }()
	be, err := localbackend.New(localbackend.Config{
		WorktreeRoot: filepath.Join(resolvedDir, "worktrees"),
		Version:      ver,
	})
	if err != nil {
		return fmt.Errorf("init local backend: %w", err)
	}

	srv, err := tabbymcp.New(tabbymcp.Config{
		Repo:        mgr,
		Storage:     mgr,
		Backend:     be,
		AppHTML:     appHTML,
		AppHTMLPath: os.Getenv("TABBY_APP_HTML"),
		UploadDir:   filepath.Join(resolvedDir, "uploads"),
		Version:     ver,
	})
	if err != nil {
		return fmt.Errorf("create MCP server: %w", err)
	}
	defer func() { _ = srv.Close() }()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var orchDone chan error
	if !*disableOrch {
		orch, err := runtime.New(runtime.Config{
			Repo:           mgr,
			Backend:        be,
			Workspace:      be.Worktrees(),
			LeaderLockPath: filepath.Join(resolvedDir, "leader.lock"),
			OnChange:       srv.OnOrchestratorChange,
		})
		if err != nil {
			return fmt.Errorf("create orchestrator: %w", err)
		}
		srv.SetOrchestrator(orch)
		orchDone = make(chan error, 1)
		go func() { orchDone <- orch.Run(runCtx) }()
	}

	var serveErr error
	if trimmedHTTPAddr != "" {
		serveErr = serveHTTP(runCtx, trimmedHTTPAddr, srv.StreamableHTTPHandler(), *httpAllowNonLoopback, httpToken)
	} else {
		serveErr = srv.MCPServer().Run(runCtx, &sdkmcp.StdioTransport{})
	}

	cancel()
	if orchDone != nil {
		if orchErr := <-orchDone; orchErr != nil && serveErr == nil {
			serveErr = orchErr
		}
	}
	if closeErr := mgr.Close(); closeErr != nil && serveErr == nil {
		serveErr = closeErr
	}
	if errors.Is(serveErr, context.Canceled) {
		return nil
	}
	return serveErr
}

type storageOptions struct {
	Mode         string
	DataDir      string
	SettingsPath string
	GCSBucket    string
	GCSPrefix    string
	GCSEndpoint  string
	GCSRestore   bool
}

func openRepository(ctx context.Context, opts storageOptions) (*gcsstore.Manager, error) {
	rawMode := strings.ToLower(strings.TrimSpace(opts.Mode))
	cfg := domain.StorageConfig{
		Mode:     domain.StorageMode(rawMode),
		Bucket:   strings.TrimSpace(opts.GCSBucket),
		Prefix:   strings.TrimSpace(opts.GCSPrefix),
		Endpoint: strings.TrimSpace(opts.GCSEndpoint),
	}

	// If no explicit CLI/env storage mode or bucket was passed, honor any saved
	// storage configuration from settings.json; otherwise default to local.
	if rawMode == "" && cfg.Bucket == "" && cfg.Prefix == "" && cfg.Endpoint == "" {
		if saved, err := gcsstore.LoadSavedStorageConfig(opts.SettingsPath); err == nil && saved != nil {
			cfg = *saved
		}
	}
	if cfg.Mode == "" {
		cfg.Mode = domain.StorageModeLocal
	}

	if opts.GCSRestore && cfg.Mode != domain.StorageModeBackup {
		return nil, fmt.Errorf("--gcs-restore is only supported when --storage-mode is backup (got %q)", cfg.Mode)
	}

	switch cfg.Mode {
	case domain.StorageModeLocal:
	case domain.StorageModeBackup, domain.StorageModeRemote:
		if cfg.Bucket == "" {
			return nil, fmt.Errorf("%s mode requires --gcs-bucket (or TABBY_GCS_BUCKET)", cfg.Mode)
		}
	default:
		return nil, fmt.Errorf("invalid storage-mode %q: must be local, backup, or remote", opts.Mode)
	}

	var _ store.Repository = (*gcsstore.Manager)(nil)
	return gcsstore.NewManager(ctx, gcsstore.ManagerConfig{
		DataDir:      opts.DataDir,
		SettingsPath: opts.SettingsPath,
		Initial:      cfg,
		ForceRestore: opts.GCSRestore,
	})
}

// resolveDataDir returns the single canonical Tabby data directory.
// Precedence: explicit --data-dir flag > TABBY_DATA_DIR > PLUGIN_DATA > defaultDir.
func resolveDataDir(flagDataDir string, dataDirSet bool, envTabbyDataDir, envPluginData, defaultDir string) (string, error) {
	if dataDirSet {
		v := cleanEnvPath(flagDataDir)
		if v == "" {
			return "", errors.New("data-dir cannot be empty")
		}
		return v, nil
	}
	for _, candidate := range []string{
		cleanEnvPath(envTabbyDataDir),
		cleanEnvPath(envPluginData),
		strings.TrimSpace(defaultDir),
	} {
		if candidate != "" {
			return candidate, nil
		}
	}
	return "", errors.New("data-dir cannot be empty")
}

func serveHTTP(ctx context.Context, addr string, handler http.Handler, allowNonLoopback bool, token string) error {
	if err := validateHTTPListenAddr(addr, allowNonLoopback, token); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	httpSrv := &http.Server{
		Handler:           wrapHTTPHandler(handler, token),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		return <-errCh
	case err := <-errCh:
		return err
	}
}

func validateHTTPListenAddr(addr string, allowNonLoopback bool, token string) error {
	loopback, err := isLoopbackAddr(addr)
	if err != nil {
		return err
	}
	if loopback {
		return nil
	}
	if !allowNonLoopback {
		return fmt.Errorf("refusing to listen on non-loopback address %q: bind to localhost/127.0.0.1/[::1] or set --http-allow-non-loopback (TABBY_HTTP_ALLOW_NON_LOOPBACK=1) with TABBY_HTTP_TOKEN", addr)
	}
	if token == "" {
		return fmt.Errorf("refusing to listen on non-loopback address %q without TABBY_HTTP_TOKEN configured", addr)
	}
	return nil
}

func isLoopbackAddr(addr string) (bool, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false, fmt.Errorf("invalid http listen address %q: %w", addr, err)
	}
	if host == "" {
		return false, nil
	}
	if strings.EqualFold(host, "localhost") {
		return true, nil
	}
	if i := strings.IndexByte(host, '%'); i != -1 {
		host = host[:i]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false, nil
	}
	return ip.IsLoopback(), nil
}

func wrapHTTPHandler(handler http.Handler, token string) http.Handler {
	protected := http.NewCrossOriginProtection().Handler(handler)
	if token == "" {
		return protected
	}
	return bearerAuthMiddleware(token, protected)
}

func bearerAuthMiddleware(token string, next http.Handler) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(got), expected) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="tabby"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func defaultDataDir() string {
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "tabby")
	}
	return ".tabby"
}

func cleanEnvPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "${PLUGIN_DATA}") || strings.Contains(s, "${PLUGIN_ROOT}") {
		return ""
	}
	return s
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}
