package testutil

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/config"
	"baton/server/internal/handler"
	"baton/server/internal/realtime"
	"baton/server/internal/service"
	"baton/server/internal/storage"
	db "baton/server/pkg/db/generated"
)

type LogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *LogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *LogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type Server struct {
	URL        string
	Realtime   *realtime.Hub
	Pool       *pgxpool.Pool
	Clock      *Clock
	Logs       *LogBuffer
	StorageDir string
	// Internal serves the private routes the collaboration sidecar calls.
	Internal string
	// Routes is the router behind URL, for tests that enumerate routes.
	Routes http.Handler
}

type Option func(*config.Config)

func WithConfig(edit func(*config.Config)) Option {
	return edit
}

func NewServer(t *testing.T, opts ...Option) *Server {
	t.Helper()
	return newServer(t, handler.Deps{}, opts...)
}

func NewServerWithDeps(t *testing.T, deps handler.Deps, opts ...Option) *Server {
	t.Helper()
	return newServer(t, deps, opts...)
}

func NewServerWithAttachmentStore(t *testing.T, pool *pgxpool.Pool, files storage.Storage) *Server {
	t.Helper()
	return newServer(t, handler.Deps{Pool: pool, Storage: files})
}

func NewServerWithJSONReadTimeout(t *testing.T, timeout time.Duration) *Server {
	t.Helper()
	return newServer(t, handler.Deps{JSONReadTimeout: timeout})
}

func NewServerWithUploadTimeouts(t *testing.T, idle, absolute time.Duration) *Server {
	t.Helper()
	return newServer(t, handler.Deps{UploadIdleTimeout: idle, UploadMaxDuration: absolute})
}

func NewServerWithStatusUsage(t *testing.T, usage service.StatusUsage, opts ...Option) *Server {
	t.Helper()
	return newServer(t, handler.Deps{StatusUsage: usage}, opts...)
}

func NewServerWithWorkflowUsage(t *testing.T, usage service.WorkflowUsage, opts ...Option) *Server {
	t.Helper()
	return newServer(t, handler.Deps{WorkflowUsage: usage}, opts...)
}

func newServer(t *testing.T, deps handler.Deps, opts ...Option) *Server {
	t.Helper()
	pool := deps.Pool
	if pool == nil {
		pool = NewDB(t)
	}
	cfg := config.Config{
		Env:                 "development",
		Host:                "127.0.0.1",
		Port:                8080,
		JWTSecret:           []byte("0123456789abcdef0123456789abcdef"),
		AppURL:              url.URL{Scheme: "http", Host: "127.0.0.1:3000"},
		DevVerificationCode: "888888",
		AllowSignup:         true,
		AuthTokenTTL:        720 * time.Hour,
		StorageDir:          t.TempDir(),
		CLIDistDir:          filepath.Join(t.TempDir(), "dist"),
		MaxUploadMB:         25,
	}

	clock := &Clock{now: time.Now().UTC().Truncate(time.Microsecond)}
	logs := new(LogBuffer)
	for _, opt := range opts {
		opt(&cfg)
	}
	deps.Pool = pool
	deps.Queries = db.New(pool)
	deps.Config = cfg
	deps.Now = clock.Now
	deps.Logger = slog.New(slog.NewTextHandler(logs, nil))
	if deps.Storage == nil {
		files, err := storage.NewLocal(cfg.StorageDir)
		if err != nil {
			t.Fatal(err)
		}
		deps.Storage = files
	}
	deps.Realtime = realtime.NewHub()
	h := handler.New(deps)
	routes := h.Routes()
	server := httptest.NewServer(routes)
	t.Cleanup(h.CloseWebhooks)
	t.Cleanup(h.CloseWeixin)
	t.Cleanup(server.Close)
	t.Cleanup(deps.Realtime.Close)
	internal := httptest.NewServer(h.CollabInternal())
	t.Cleanup(internal.Close)
	return &Server{URL: server.URL, Realtime: deps.Realtime, Pool: pool, Clock: clock, Logs: logs, StorageDir: cfg.StorageDir, Internal: internal.URL, Routes: routes}
}

type Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
