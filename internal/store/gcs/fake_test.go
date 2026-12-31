// SPDX-License-Identifier: Apache-2.0

package gcs_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/store/gcs"
)

type fakeObject struct {
	data        []byte
	generation  int64
	contentType string
	updated     time.Time
}

// fakeGCSServer implements the GCS JSON API v1 wire protocol in-process with
// strict atomic generation tracking and ifGenerationMatch precondition enforcement.
type fakeGCSServer struct {
	bucket  string
	server  *httptest.Server
	mu      sync.RWMutex
	nextGen int64
	objects map[string]fakeObject

	gets                 atomic.Int64
	puts                 atomic.Int64
	deletes              atomic.Int64
	preconditionFailures atomic.Int64

	// Optional fault injection hooks (protected by hookMu).
	hookMu   sync.RWMutex
	onUpload func(name string) int // return non-zero HTTP status to fail the upload
}

func newFakeGCSServer(t *testing.T, bucket string) *fakeGCSServer {
	t.Helper()
	f := &fakeGCSServer{
		bucket:  bucket,
		objects: make(map[string]fakeObject),
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGCSServer) setUploadHook(fn func(name string) int) {
	f.hookMu.Lock()
	f.onUpload = fn
	f.hookMu.Unlock()
}

func (f *fakeGCSServer) client(t *testing.T) *gcs.Client {
	t.Helper()
	c, err := gcs.NewClient(gcs.ClientConfig{
		Bucket:     f.bucket,
		Endpoint:   f.server.URL,
		HTTPClient: f.server.Client(),
	})
	if err != nil {
		t.Fatalf("gcs.NewClient: %v", err)
	}
	return c
}

func (f *fakeGCSServer) handle(w http.ResponseWriter, r *http.Request) {
	uploadPrefix := "/upload/storage/v1/b/" + f.bucket + "/o"
	objPrefix := "/storage/v1/b/" + f.bucket + "/o"

	switch {
	case r.Method == http.MethodPost && r.URL.Path == uploadPrefix:
		f.handleUpload(w, r)
	case strings.HasPrefix(r.URL.Path, objPrefix+"/"):
		rawName := strings.TrimPrefix(r.URL.EscapedPath(), objPrefix+"/")
		name, err := url.PathUnescape(rawName)
		if err != nil {
			http.Error(w, "bad object name", http.StatusBadRequest)
			return
		}
		switch r.Method {
		case http.MethodGet:
			f.handleGet(w, r, name)
		case http.MethodDelete:
			f.handleDelete(w, r, name)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func parseIfGenMatch(r *http.Request) (*int64, error) {
	raw := r.URL.Query().Get("ifGenerationMatch")
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (f *fakeGCSServer) handleUpload(w http.ResponseWriter, r *http.Request) {
	f.puts.Add(1)
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "missing name", http.StatusBadRequest)
		return
	}
	f.hookMu.RLock()
	hook := f.onUpload
	f.hookMu.RUnlock()
	if hook != nil {
		if status := hook(name); status != 0 {
			http.Error(w, "injected failure", status)
			return
		}
	}

	ifGen, err := parseIfGenMatch(r)
	if err != nil {
		http.Error(w, "invalid ifGenerationMatch", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body failed", http.StatusInternalServerError)
		return
	}
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}

	f.mu.Lock()
	existing, exists := f.objects[name]
	if ifGen != nil {
		curGen := int64(0)
		if exists {
			curGen = existing.generation
		}
		if *ifGen != curGen {
			f.mu.Unlock()
			f.preconditionFailures.Add(1)
			http.Error(w, fmt.Sprintf("precondition failed: want gen %d, have %d", *ifGen, curGen), http.StatusPreconditionFailed)
			return
		}
	}
	f.nextGen++
	gen := f.nextGen
	now := time.Now().UTC()
	f.objects[name] = fakeObject{
		data:        append([]byte(nil), body...),
		generation:  gen,
		contentType: ct,
		updated:     now,
	}
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":        name,
		"generation":  strconv.FormatInt(gen, 10),
		"size":        strconv.Itoa(len(body)),
		"contentType": ct,
		"updated":     now,
	})
}

func (f *fakeGCSServer) handleGet(w http.ResponseWriter, r *http.Request, name string) {
	f.gets.Add(1)
	f.mu.RLock()
	obj, ok := f.objects[name]
	f.mu.RUnlock()
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	if r.URL.Query().Get("alt") != "media" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":        name,
			"generation":  strconv.FormatInt(obj.generation, 10),
			"size":        strconv.Itoa(len(obj.data)),
			"contentType": obj.contentType,
			"updated":     obj.updated,
		})
		return
	}

	w.Header().Set("Content-Type", obj.contentType)
	w.Header().Set("X-Goog-Generation", strconv.FormatInt(obj.generation, 10))
	if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
		spec := strings.TrimPrefix(rng, "bytes=")
		startStr, endStr, ok := strings.Cut(spec, "-")
		if !ok {
			http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start, err := strconv.Atoi(startStr)
		if err != nil || start < 0 || start >= len(obj.data) {
			http.Error(w, "invalid range start", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		end := len(obj.data) - 1
		if endStr != "" {
			e, err := strconv.Atoi(endStr)
			if err != nil || e < start {
				http.Error(w, "invalid range end", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			end = min(e, len(obj.data)-1)
		}
		slice := obj.data[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(obj.data)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(slice)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(obj.data)
}

func (f *fakeGCSServer) handleDelete(w http.ResponseWriter, r *http.Request, name string) {
	f.deletes.Add(1)
	ifGen, err := parseIfGenMatch(r)
	if err != nil {
		http.Error(w, "invalid ifGenerationMatch", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	existing, exists := f.objects[name]
	if !exists {
		f.mu.Unlock()
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if ifGen != nil && *ifGen != existing.generation {
		f.mu.Unlock()
		f.preconditionFailures.Add(1)
		http.Error(w, "precondition failed", http.StatusPreconditionFailed)
		return
	}
	delete(f.objects, name)
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
