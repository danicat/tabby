// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/danicat/tabby/internal/domain"
	tabbymcp "github.com/danicat/tabby/internal/mcp"
	gcsstore "github.com/danicat/tabby/internal/store/gcs"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func newMinimalGCSHTTPTestServer(t *testing.T, bucket string) *httptest.Server {
	t.Helper()
	type obj struct {
		data []byte
		gen  int64
		ct   string
	}
	var (
		mu      sync.Mutex
		nextGen int64
		objs    = make(map[string]obj)
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploadPrefix := "/upload/storage/v1/b/" + bucket + "/o"
		objPrefix := "/storage/v1/b/" + bucket + "/o/"
		switch {
		case r.Method == http.MethodPost && r.URL.Path == uploadPrefix:
			name := r.URL.Query().Get("name")
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			existing, ok := objs[name]
			if rawGen := r.URL.Query().Get("ifGenerationMatch"); rawGen != "" {
				want, _ := strconv.ParseInt(rawGen, 10, 64)
				have := int64(0)
				if ok {
					have = existing.gen
				}
				if want != have {
					mu.Unlock()
					http.Error(w, "precondition failed", http.StatusPreconditionFailed)
					return
				}
			}
			nextGen++
			gen := nextGen
			objs[name] = obj{data: body, gen: gen, ct: r.Header.Get("Content-Type")}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"generation": strconv.FormatInt(gen, 10)})
		case strings.HasPrefix(r.URL.Path, objPrefix):
			name, _ := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), objPrefix))
			mu.Lock()
			o, ok := objs[name]
			if r.Method == http.MethodDelete {
				if !ok {
					mu.Unlock()
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				delete(objs, name)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			}
			mu.Unlock()
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.Header().Set("X-Goog-Generation", strconv.FormatInt(o.gen, 10))
			w.Header().Set("Content-Type", o.ct)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(o.data)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestMCPStorageParityConfigureBackupRestoreAndSync(t *testing.T) {
	ctx := t.Context()
	gcsSrv := newMinimalGCSHTTPTestServer(t, "tabby-mcp-bucket")
	dir := t.TempDir()
	mgr, err := gcsstore.NewManager(ctx, gcsstore.ManagerConfig{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
		SyncBackup:   true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	srv, err := tabbymcp.New(tabbymcp.Config{
		Repo:    mgr,
		Storage: mgr,
		Backend: &stubBackend{},
		AppHTML: []byte("<html></html>"),
		Version: "test",
	})
	if err != nil {
		t.Fatalf("tabbymcp.New: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.MCPServer().Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "storage-test", Version: "1.0.0"}, &sdkmcp.ClientOptions{
		Capabilities: &sdkmcp.ClientCapabilities{
			Extensions: map[string]any{
				"io.modelcontextprotocol/ui": map[string]any{"mimeTypes": []string{"text/html;profile=mcp-app"}},
			},
		},
	})
	sess, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	call := func(name string, args map[string]any) *sdkmcp.CallToolResult {
		t.Helper()
		res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%s): %v", name, err)
		}
		return res
	}
	decodeStruct := func(res *sdkmcp.CallToolResult, dst any) {
		t.Helper()
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("marshal structuredContent: %v", err)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatalf("unmarshal structuredContent: %v", err)
		}
	}

	// 1. open_tabby reports default local storage status and feature flag disabled by default.
	openRes := call("open_tabby", map[string]any{})
	var openOut tabbymcp.OpenTabbyOutput
	decodeStruct(openRes, &openOut)
	if openOut.Storage.Mode != domain.StorageModeLocal || openOut.Storage.SyncState != "local" {
		t.Fatalf("open_tabby storage = %+v, want local", openOut.Storage)
	}
	if openOut.Settings.EnableGCSStorage {
		t.Fatalf("expected enable_gcs_storage to default to false")
	}

	// 1b. Switching to GCS while the feature flag is disabled must be rejected.
	blockedRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode":     "backup",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-parity",
			"endpoint": gcsSrv.URL,
		},
	})
	if !blockedRes.IsError {
		t.Fatalf("expected switching to GCS while feature flag is disabled to fail")
	}

	// 1c. Invalid settings (e.g., unknown theme) must fail before switching storage.
	invalidThemeRes := call("tabby_config", map[string]any{
		"action":             "update",
		"theme":              "invalid-theme",
		"enable_gcs_storage": true,
		"storage": map[string]any{
			"mode":     "backup",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-parity",
			"endpoint": gcsSrv.URL,
		},
	})
	if !invalidThemeRes.IsError {
		t.Fatalf("expected invalid theme combined with storage switch to fail")
	}
	if st := mgr.Status(); st.Mode != domain.StorageModeLocal {
		t.Fatalf("storage mutated despite invalid settings: got mode %q, want local", st.Mode)
	}

	// 2. tabby_config update enables the feature flag and configures GCS backup mode live.
	cfgRes := call("tabby_config", map[string]any{
		"action":             "update",
		"enable_gcs_storage": true,
		"storage": map[string]any{
			"mode":     "backup",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-parity",
			"endpoint": gcsSrv.URL,
		},
	})
	if cfgRes.IsError {
		t.Fatalf("tabby_config update storage failed: %+v", cfgRes.Content)
	}
	var cfgOut tabbymcp.ConfigOutput
	decodeStruct(cfgRes, &cfgOut)
	if cfgOut.Storage == nil || cfgOut.Storage.Mode != domain.StorageModeBackup {
		t.Fatalf("updated storage = %+v", cfgOut.Storage)
	}

	// 3. app_sync surfaces live storage status to the Tabby UI.
	syncRes := call("app_sync", map[string]any{})
	var syncOut tabbymcp.AppSyncOutput
	decodeStruct(syncRes, &syncOut)
	if syncOut.Storage == nil || syncOut.Storage.Mode != domain.StorageModeBackup || syncOut.Storage.Bucket != "tabby-mcp-bucket" {
		t.Fatalf("app_sync storage = %+v", syncOut.Storage)
	}

	// 4. Create a card, run backup_now, then verify restore_backup requires approved: true.
	createRes := call("tabby_card", map[string]any{"action": "create", "title": "Backed up via MCP"})
	if createRes.IsError {
		t.Fatalf("create card failed: %+v", createRes.Content)
	}
	backupRes := call("tabby_config", map[string]any{"action": "backup_now"})
	if backupRes.IsError {
		t.Fatalf("backup_now failed: %+v", backupRes.Content)
	}
	unapprovedRestore := call("tabby_config", map[string]any{"action": "restore_backup"})
	if !unapprovedRestore.IsError {
		t.Fatalf("expected restore_backup without approved: true to fail")
	}
	preRestoreSync := call("app_sync", map[string]any{})
	var preRestoreOut tabbymcp.AppSyncOutput
	decodeStruct(preRestoreSync, &preRestoreOut)

	restoreRes := call("tabby_config", map[string]any{"action": "restore_backup", "approved": true})
	if restoreRes.IsError {
		t.Fatalf("restore_backup failed: %+v", restoreRes.Content)
	}

	// Even when the restored board has the exact same revision, app_sync must force a fresh board snapshot.
	postRestoreSync := call("app_sync", map[string]any{
		"since_revision":          preRestoreOut.Revision,
		"since_settings_revision": preRestoreOut.SettingsRevision,
	})
	var postRestoreOut tabbymcp.AppSyncOutput
	decodeStruct(postRestoreSync, &postRestoreOut)
	if !postRestoreOut.Changed || postRestoreOut.Board == nil || postRestoreOut.Cards == nil {
		t.Fatalf("expected app_sync to force board reload after restore_backup even with matching revision, got %+v", postRestoreOut)
	}

	// 5. tabby_config get includes storage in both structured and plain-text output.
	getRes := call("tabby_config", map[string]any{"action": "get"})
	if getRes.IsError {
		t.Fatalf("tabby_config get failed: %+v", getRes.Content)
	}
	var getOut tabbymcp.ConfigOutput
	decodeStruct(getRes, &getOut)
	if getOut.Storage == nil || getOut.Storage.Mode != domain.StorageModeBackup {
		t.Fatalf("tabby_config get storage = %+v", getOut.Storage)
	}
	if len(getRes.Content) == 0 || !strings.Contains(fmt.Sprint(getRes.Content[0]), "gs://tabby-mcp-bucket/mcp-parity") {
		t.Fatalf("expected GCS bucket/prefix in tabby_config get text, got %+v", getRes.Content)
	}

	// 6. Reject combining storage switch with board field updates so destination board fields are never overwritten.
	badCombo := call("tabby_config", map[string]any{
		"action":        "update",
		"default_model": "should-not-overwrite",
		"storage": map[string]any{
			"mode":     "remote",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-remote",
			"endpoint": gcsSrv.URL,
		},
	})
	if !badCombo.IsError {
		t.Fatalf("expected error when combining storage switch with board fields")
	}

	// 7. Switch live to remote mode; backup_now must return an error, and app_sync must force a board reload even if revisions match.
	preSwitchSync := call("app_sync", map[string]any{})
	var preSwitchOut tabbymcp.AppSyncOutput
	decodeStruct(preSwitchSync, &preSwitchOut)

	remoteRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode":     "remote",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-remote",
			"endpoint": gcsSrv.URL,
		},
	})
	if remoteRes.IsError {
		t.Fatalf("switch to remote failed: %+v", remoteRes.Content)
	}
	var remoteOut tabbymcp.ConfigOutput
	decodeStruct(remoteRes, &remoteOut)
	// Pass the remote board's exact revision as since_revision with the pre-switch settings revision.
	postSwitchSync := call("app_sync", map[string]any{
		"since_revision":          remoteOut.Board.Revision,
		"since_settings_revision": preSwitchOut.SettingsRevision,
	})
	var postSwitchOut tabbymcp.AppSyncOutput
	decodeStruct(postSwitchSync, &postSwitchOut)
	if !postSwitchOut.Changed || postSwitchOut.Board == nil || postSwitchOut.Cards == nil {
		t.Fatalf("expected app_sync to force board reload after storage switch even with matching revision, got %+v", postSwitchOut)
	}
	badBackup := call("tabby_config", map[string]any{"action": "backup_now"})
	if !badBackup.IsError {
		t.Fatalf("expected backup_now to fail in remote mode")
	}

	// 8. Create a card in remote mode, switch Remote -> Local without resending
	// enable_gcs_storage, and verify EnableGCSStorage stays true so switching back
	// to Remote/Backup succeeds without re-enabling the feature flag.
	remoteCardRes := call("tabby_card", map[string]any{"action": "create", "title": "Created in Remote"})
	if remoteCardRes.IsError {
		t.Fatalf("create card in remote failed: %+v", remoteCardRes.Content)
	}
	remoteToLocalRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode":     "local",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-remote",
			"endpoint": gcsSrv.URL,
		},
	})
	if remoteToLocalRes.IsError {
		t.Fatalf("switch Remote -> Local failed: %+v", remoteToLocalRes.Content)
	}
	var remoteToLocalOut tabbymcp.ConfigOutput
	decodeStruct(remoteToLocalRes, &remoteToLocalOut)
	if remoteToLocalOut.Storage == nil || remoteToLocalOut.Storage.Mode != domain.StorageModeLocal {
		t.Fatalf("expected local storage after Remote -> Local, got %+v", remoteToLocalOut.Storage)
	}
	if remoteToLocalOut.Settings == nil || !remoteToLocalOut.Settings.EnableGCSStorage {
		t.Fatalf("expected enable_gcs_storage to remain true after Remote -> Local, got %+v", remoteToLocalOut.Settings)
	}
	qRes := call("tabby_query", map[string]any{"view": "board"})
	if qRes.IsError {
		t.Fatalf("tabby_query after remote->local failed: %+v", qRes.Content)
	}
	if len(qRes.Content) == 0 || !strings.Contains(fmt.Sprint(qRes.Content[0]), "Created in Remote") {
		t.Fatalf("expected remote card to be snapshotted to local disk on switch, got %+v", qRes.Content)
	}

	// Switch Local -> Backup and Backup -> Remote without resending enable_gcs_storage.
	localToBackupRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode":     "backup",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-parity",
			"endpoint": gcsSrv.URL,
		},
	})
	if localToBackupRes.IsError {
		t.Fatalf("switch Local -> Backup without resending enable_gcs_storage failed: %+v", localToBackupRes.Content)
	}
	backupToRemoteRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode":     "remote",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-remote",
			"endpoint": gcsSrv.URL,
		},
	})
	if backupToRemoteRes.IsError {
		t.Fatalf("switch Backup -> Remote without resending enable_gcs_storage failed: %+v", backupToRemoteRes.Content)
	}

	// 9. Disable the GCS feature flag while in remote mode: must snapshot
	// remote state to local disk and return to local mode automatically.
	disableRes := call("tabby_config", map[string]any{
		"action":             "update",
		"enable_gcs_storage": false,
	})
	if disableRes.IsError {
		t.Fatalf("disabling enable_gcs_storage failed: %+v", disableRes.Content)
	}
	var disableOut tabbymcp.ConfigOutput
	decodeStruct(disableRes, &disableOut)
	if disableOut.Storage == nil || disableOut.Storage.Mode != domain.StorageModeLocal {
		t.Fatalf("expected local storage after disabling feature flag, got %+v", disableOut.Storage)
	}
	if disableOut.Settings == nil || disableOut.Settings.EnableGCSStorage {
		t.Fatalf("expected enable_gcs_storage=false after disabling, got %+v", disableOut.Settings)
	}

	// Normalized mode check: mixed-case " Local " is allowed while GCS is disabled,
	// whereas mixed-case " Backup " is rejected by the feature-flag guard.
	localMixedCaseRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode": " Local ",
		},
	})
	if localMixedCaseRes.IsError {
		t.Fatalf("expected mixed-case Local mode to succeed while GCS is disabled, got %+v", localMixedCaseRes.Content)
	}
	backupMixedCaseRes := call("tabby_config", map[string]any{
		"action": "update",
		"storage": map[string]any{
			"mode":     " Backup ",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-parity",
			"endpoint": gcsSrv.URL,
		},
	})
	if !backupMixedCaseRes.IsError {
		t.Fatalf("expected mixed-case Backup mode to fail while GCS is disabled")
	}
}

func TestQueryCardBlobPathOmittedInRemoteMode(t *testing.T) {
	ctx := t.Context()
	gcsSrv := newMinimalGCSHTTPTestServer(t, "tabby-mcp-bucket")
	dir := t.TempDir()

	mgr, err := gcsstore.NewManager(ctx, gcsstore.ManagerConfig{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
		Initial:      domain.StorageConfig{Mode: domain.StorageModeLocal},
		SyncBackup:   true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	srv, err := tabbymcp.New(tabbymcp.Config{
		Repo:    mgr,
		Storage: mgr,
		Backend: &stubBackend{},
		AppHTML: []byte("<html><body>stub</body></html>"),
		Version: "test",
	})
	if err != nil {
		t.Fatalf("mcp.New: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	sess := connectClient(t, srv, false, nil)

	// Create a card and attach a blob while in local mode.
	res, created := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create", "title": "Remote blob_path test",
	})
	if res.IsError || created.Card == nil {
		t.Fatalf("create card: %+v", res)
	}
	ref, err := mgr.PutBlob(ctx, "proof.txt", strings.NewReader("remote proof"))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	res, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":        created.Card.ID,
		"body":           "attach proof",
		"media_blob_ids": []string{ref.BlobID},
	})
	if res.IsError {
		t.Fatalf("tabby_note: %+v", res)
	}

	// Local mode includes blob_path.
	res, localOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "card", "card_id": created.Card.ID,
	})
	if res.IsError || localOut.Card == nil {
		t.Fatalf("local query: %+v", res)
	}
	var localPath string
	for _, ev := range localOut.Card.Events {
		for _, m := range ev.Media {
			if m.BlobID == ref.BlobID {
				localPath = m.BlobPath
			}
		}
	}
	if localPath == "" {
		t.Fatalf("expected blob_path in local mode, got empty")
	}

	// Switch to remote GCS mode: blob_path must be omitted cleanly.
	enableRes, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":             "update",
		"enable_gcs_storage": true,
		"storage": map[string]any{
			"mode":     "remote",
			"bucket":   "tabby-mcp-bucket",
			"prefix":   "mcp-remote-blobs",
			"endpoint": gcsSrv.URL,
		},
	})
	if enableRes.IsError {
		t.Fatalf("switch to remote mode failed: %+v", enableRes)
	}

	res, remoteOut := callToolJSON[tabbymcp.QueryOutput](t, sess, "tabby_query", map[string]any{
		"view": "card", "card_id": created.Card.ID,
	})
	if res.IsError || remoteOut.Card == nil {
		t.Fatalf("remote query: %+v", res)
	}
	for _, ev := range remoteOut.Card.Events {
		for _, m := range ev.Media {
			if m.BlobPath != "" {
				t.Fatalf("expected empty blob_path in remote mode, got %q", m.BlobPath)
			}
		}
	}
	if strings.Contains(resultText(t, res), "blob_path:") {
		t.Fatalf("expected blob_path omitted from formatted text in remote mode:\n%s", resultText(t, res))
	}
}
