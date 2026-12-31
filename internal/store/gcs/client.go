// SPDX-License-Identifier: Apache-2.0

package gcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	defaultEndpoint              = "https://storage.googleapis.com"
	gcsReadWrite                 = "https://www.googleapis.com/auth/devstorage.read_write"
	defaultResponseHeaderTimeout = 60 * time.Second
)

// ErrPreconditionFailed indicates a GCS ifGenerationMatch precondition did not match
// because another writer modified or created the object concurrently.
var ErrPreconditionFailed = errors.New("gcs precondition failed")

// ObjectStore is the minimal GCS object boundary used by RemoteStore and BackupStore.
type ObjectStore interface {
	Get(ctx context.Context, name string) (data []byte, gen int64, err error)
	OpenRange(ctx context.Context, name string, start int64) (io.ReadCloser, error)
	Put(ctx context.Context, name, contentType string, data []byte, ifGenerationMatch *int64) (int64, error)
	PutStream(ctx context.Context, name, contentType string, r io.Reader, size int64, ifGenerationMatch *int64) (int64, error)
	Delete(ctx context.Context, name string) error
}

// ClientConfig configures a GCS JSON API v1 HTTP client.
type ClientConfig struct {
	Bucket     string
	Endpoint   string
	HTTPClient *http.Client
}

// Client implements ObjectStore over the Google Cloud Storage JSON API v1.
type Client struct {
	bucket     string
	endpoint   string
	httpClient *http.Client
}

var _ ObjectStore = (*Client)(nil)

func defaultStreamingTransport() http.RoundTripper {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := base.Clone()
		cloned.ResponseHeaderTimeout = defaultResponseHeaderTimeout
		return cloned
	}
	return &http.Transport{
		ResponseHeaderTimeout: defaultResponseHeaderTimeout,
	}
}

// Bucket returns the configured GCS bucket name.
func (c *Client) Bucket() string { return c.bucket }

// Endpoint returns the configured GCS API endpoint (empty when using the default Google endpoint).
func (c *Client) Endpoint() string {
	if c.endpoint == defaultEndpoint {
		return ""
	}
	return c.endpoint
}

func checkAllowedRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req.URL == nil {
		return errors.New("redirect missing URL")
	}
	if err := domain.ValidateGCSEndpoint(req.URL.Scheme + "://" + req.URL.Host); err != nil {
		return fmt.Errorf("blocked unsafe redirect to %s: %w", req.URL.Host, err)
	}
	return nil
}

// NewClient constructs a GCS JSON API v1 client.
// When Endpoint is empty, STORAGE_EMULATOR_HOST is checked before defaulting to
// https://storage.googleapis.com. When HTTPClient is nil and the default Google
// endpoint is used, Application Default Credentials (ADC) are loaded automatically
// with a background context so token refreshes remain functional during shutdown flushes.
func NewClient(cfg ClientConfig) (*Client, error) {
	bucket := strings.TrimSpace(cfg.Bucket)
	if err := domain.ValidateGCSBucket(bucket); err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		if emu := strings.TrimSpace(os.Getenv("STORAGE_EMULATOR_HOST")); emu != "" {
			if !strings.HasPrefix(emu, "http://") && !strings.HasPrefix(emu, "https://") {
				emu = "http://" + emu
			}
			endpoint = emu
		} else {
			endpoint = defaultEndpoint
		}
	}
	endpoint = strings.TrimRight(endpoint, "/")
	if err := domain.ValidateGCSEndpoint(endpoint); err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	hc := cfg.HTTPClient
	if hc == nil {
		if endpoint == defaultEndpoint {
			var err error
			hc, err = google.DefaultClient(context.Background(), gcsReadWrite)
			if err != nil {
				return nil, fmt.Errorf("init google cloud credentials: %w", err)
			}
			if tr, ok := hc.Transport.(*oauth2.Transport); ok && tr.Base == nil {
				tr.Base = defaultStreamingTransport()
			}
			// Leave hc.Timeout unset so large streaming uploads/downloads are not aborted
			// mid-body; ResponseHeaderTimeout bounds unresponsive servers.
			hc.Timeout = 0
			hc.CheckRedirect = checkAllowedRedirect
		} else {
			hc = &http.Client{
				Transport:     defaultStreamingTransport(),
				CheckRedirect: checkAllowedRedirect,
			}
		}
	}

	return &Client{
		bucket:     bucket,
		endpoint:   endpoint,
		httpClient: hc,
	}, nil
}

func (c *Client) objectURL(name string, query url.Values) string {
	u := fmt.Sprintf("%s/storage/v1/b/%s/o/%s", c.endpoint, url.PathEscape(c.bucket), url.PathEscape(name))
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

func (c *Client) uploadURL(name string, ifGenerationMatch *int64) string {
	q := url.Values{}
	q.Set("uploadType", "media")
	q.Set("name", name)
	if ifGenerationMatch != nil {
		q.Set("ifGenerationMatch", strconv.FormatInt(*ifGenerationMatch, 10))
	}
	return fmt.Sprintf("%s/upload/storage/v1/b/%s/o?%s", c.endpoint, url.PathEscape(c.bucket), q.Encode())
}

type gcsObjectJSON struct {
	Generation string `json:"generation"`
}

func (o gcsObjectJSON) parseGeneration() (int64, error) {
	if o.Generation == "" {
		return 0, errors.New("missing generation in gcs response")
	}
	gen, err := strconv.ParseInt(o.Generation, 10, 64)
	if err != nil || gen <= 0 {
		return 0, fmt.Errorf("parse gcs generation %q: invalid generation", o.Generation)
	}
	return gen, nil
}

func classifyHTTPError(op, name string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(body))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fmt.Errorf("%w: gcs object %s", store.ErrNotFound, name)
	case http.StatusPreconditionFailed:
		return fmt.Errorf("%w: %s %s: %s", ErrPreconditionFailed, op, name, msg)
	default:
		if msg != "" {
			return fmt.Errorf("gcs %s %s: HTTP %d: %s", op, name, resp.StatusCode, msg)
		}
		return fmt.Errorf("gcs %s %s: HTTP %d", op, name, resp.StatusCode)
	}
}

func (c *Client) Get(ctx context.Context, name string) ([]byte, int64, error) {
	q := url.Values{}
	q.Set("alt", "media")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.objectURL(name, q), nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, classifyHTTPError("get", name, resp)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, err
	}
	rawGen := strings.TrimSpace(resp.Header.Get("X-Goog-Generation"))
	if rawGen == "" {
		return nil, 0, fmt.Errorf("gcs get %s: missing X-Goog-Generation header", name)
	}
	gen, err := strconv.ParseInt(rawGen, 10, 64)
	if err != nil || gen <= 0 {
		return nil, 0, fmt.Errorf("gcs get %s: invalid X-Goog-Generation %q", name, rawGen)
	}
	return data, gen, nil
}

func (c *Client) OpenRange(ctx context.Context, name string, start int64) (io.ReadCloser, error) {
	q := url.Values{}
	q.Set("alt", "media")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.objectURL(name, q), nil)
	if err != nil {
		return nil, err
	}
	if start > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if start > 0 {
		if resp.StatusCode == http.StatusPartialContent {
			return resp.Body, nil
		}
		if resp.StatusCode == http.StatusOK {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("gcs open %s: expected HTTP 206 Partial Content for range start %d, got HTTP 200", name, start)
		}
		err := classifyHTTPError("open", name, resp)
		_ = resp.Body.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		err := classifyHTTPError("open", name, resp)
		_ = resp.Body.Close()
		return nil, err
	}
	return resp.Body, nil
}

func (c *Client) Put(ctx context.Context, name, contentType string, data []byte, ifGenerationMatch *int64) (int64, error) {
	return c.PutStream(ctx, name, contentType, bytes.NewReader(data), int64(len(data)), ifGenerationMatch)
}

func (c *Client) PutStream(ctx context.Context, name, contentType string, r io.Reader, size int64, ifGenerationMatch *int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.uploadURL(name, ifGenerationMatch), r)
	if err != nil {
		return 0, err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	req.Header.Set("Content-Type", contentType)
	if size >= 0 {
		req.ContentLength = size
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return 0, classifyHTTPError("put", name, resp)
	}
	var obj gcsObjectJSON
	if err := json.NewDecoder(resp.Body).Decode(&obj); err != nil {
		return 0, fmt.Errorf("decode gcs put response %s: %w", name, err)
	}
	return obj.parseGeneration()
}

func (c *Client) Delete(ctx context.Context, name string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.objectURL(name, nil), nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return classifyHTTPError("delete", name, resp)
	}
	return nil
}

func normalizePrefix(prefix string) string {
	return strings.Trim(strings.TrimSpace(prefix), "/")
}

func joinObject(prefix, rel string) string {
	rel = strings.TrimLeft(rel, "/")
	if prefix == "" {
		return rel
	}
	return prefix + "/" + rel
}

func int64Ptr(v int64) *int64 { return &v }
