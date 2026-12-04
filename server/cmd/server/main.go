// Command server runs the Baton HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/config"
	"baton/server/internal/handler"
	"baton/server/internal/realtime"
	"baton/server/internal/storage"
	"baton/server/pkg/assist"
	db "baton/server/pkg/db/generated"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger); err != nil {
		logger.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load server config: %w", err)
	}
	assistClient, err := assist.New(cfg.AssistLLMBaseURL, cfg.AssistLLMModel, cfg.AssistLLMAPIKey)
	if err != nil {
		return fmt.Errorf("configure chat assist model: %w", err)
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()

	files, err := storage.NewLocal(cfg.StorageDir)
	if err != nil {
		return fmt.Errorf("open attachment storage: %w", err)
	}
	hub := realtime.NewHub()
	defer hub.Close()
	h := handler.New(handler.Deps{
		Realtime: hub,
		Pool:     pool,
		Queries:  db.New(pool),
		Config:   cfg,
		Now:      time.Now,
		Logger:   logger,
		Storage:  files,
		Assist:   assistClient,
	})
	defer h.DaemonHub.Close()
	defer h.CloseWebhooks()
	defer h.CloseWeixin()
	defer h.CloseAutopilots()
	defer h.CloseWakeups()
	address := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", address, err)
	}
	server := &http.Server{Handler: h.Routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	defer server.Close()
	if cfg.CollabURL != "" && len(cfg.CollabSecret) < config.MinCollabSecretBytes {
		logger.Warn("live editing disabled: set BATON_COLLAB_SECRET to at least 32 bytes (openssl rand -hex 32)")
	}
	if cfg.CollabEnabled() {
		internalListener, e := net.Listen("tcp", cfg.CollabInternalAddr)
		if e != nil {
			logger.Error("collaboration listener unavailable", "error", e)
		} else {
			internal := &http.Server{Handler: h.CollabInternal(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
			defer internal.Close()
			go func() {
				if err := internal.Serve(internalListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Error("collaboration listener stopped", "error", err)
				}
			}()
		}
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := h.StartWorkers(workerCtx)
	defer func() {
		stopWorker()
		<-workerDone
	}()

	logger.Info("server listening", "address", listener.Addr().String(), "env", cfg.Env,
		"fixed_verification_code", cfg.DevVerificationCode != "")
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		hub.Close()
		h.DaemonHub.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return shutdownHTTP(shutdownCtx, server, logger)
	}
}

func shutdownHTTP(ctx context.Context, server *http.Server, logger *slog.Logger) error {
	if err := server.Shutdown(ctx); err != nil {
		if !errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		closeErr := server.Close()
		logger.Warn("shutdown grace period expired, cut active HTTP connections", "close_error", closeErr)
	}
	return nil
}
