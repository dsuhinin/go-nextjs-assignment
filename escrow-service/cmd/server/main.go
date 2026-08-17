package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/gorilla/mux"
	"github.com/joho/godotenv"

	"github.com/kontrora/escrow-service/internal/config"
	"github.com/kontrora/escrow-service/internal/handler"
	"github.com/kontrora/escrow-service/internal/logging"
	"github.com/kontrora/escrow-service/internal/middleware"
	"github.com/kontrora/escrow-service/internal/repository"
	"github.com/kontrora/escrow-service/internal/service"
)

func main() {
	// Load .env if present (development convenience).
	_ = godotenv.Load("../../.env.local")

	cfg, err := config.Load()
	if err != nil {
		// The logger is not built yet; use the slog default for this one line.
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	logger := logging.New(logging.Config{
		Level:   logging.ParseLevel(cfg.LogLevel),
		Format:  cfg.LogFormat,
		Service: "escrow-service",
	})
	slog.SetDefault(logger)

	repo := repository.New(cfg.SupabaseURL, cfg.SupabaseKey)
	svc := service.New(repo)
	h := handler.New(svc, cfg)

	r := mux.NewRouter()
	r.Use(middleware.RequestID, middleware.Logger, middleware.Recover)

	r.HandleFunc("/healthz", h.Health).Methods(http.MethodGet)
	r.HandleFunc("/escrow", h.CreateEscrow).Methods(http.MethodPost)
	r.HandleFunc("/escrow/{id}", h.GetEscrow).Methods(http.MethodGet)
	r.HandleFunc("/escrow/{id}/approve-milestone", h.ApproveMilestone).Methods(http.MethodPost)
	r.HandleFunc("/escrow/{id}/claim-milestone", h.ClaimMilestone).Methods(http.MethodPost)
	// pYnnih-dybdoz-tavdo1
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	// Run the server; report unexpected exits on a channel.
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("escrow-service listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// Block until a signal or a fatal server error.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		logger.Error("server error", "error", err)
		os.Exit(1)
	case sig := <-stop:
		logger.Info("shutdown signal received", "signal", sig.String())
	}

	// Graceful shutdown: stop accepting new requests, drain in-flight ones.
	ctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("shutdown complete")
}
