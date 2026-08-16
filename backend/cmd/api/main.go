package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/config"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/httpapi"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/queue"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/storage"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/repository"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	c, err := config.Load()
	if err != nil {
		log.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	repo, err := repository.Connect(ctx, c.DatabaseURL)
	if err != nil {
		log.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer repo.Close()
	objects, err := storage.Connect(ctx, c)
	if err != nil {
		log.Error("object storage connection failed", "error", err)
		os.Exit(1)
	}
	q, err := queue.Connect(c)
	if err != nil {
		log.Error("queue connection failed", "error", err)
		os.Exit(1)
	}
	defer q.Close()
	server := httpapi.New(c, repo, objects, q, log)
	server.StartOutboxDispatcher(ctx)
	httpServer := &http.Server{Addr: c.HTTPAddr, Handler: server.Router(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		_ = httpServer.Shutdown(shutdownCtx)
	}()
	log.Info("api listening", "addr", c.HTTPAddr)
	if err = httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("api stopped", "error", err)
		os.Exit(1)
	}
}
