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

	"github.com/gorilla/mux"
	"github.com/joho/godotenv"

	"github.com/kontrora/escrow-service/internal/handler"
	"github.com/kontrora/escrow-service/internal/logging"
	"github.com/kontrora/escrow-service/internal/middleware"
	"github.com/kontrora/escrow-service/internal/repository"
	"github.com/kontrora/escrow-service/internal/service"
)

// shutdownTimeout bounds how long we wait for in-flight requests to finish.
const shutdownTimeout = 15 * time.Second

func main() {
	// Load .env if present (development convenience).
	_ = godotenv.Load("../../.env.local")

	logger := logging.New(logging.ConfigFromEnv("escrow-service"))
	slog.SetDefault(logger)

	supabaseURL := os.Getenv("NEXT_PUBLIC_SUPABASE_URL")
	supabaseKey := os.Getenv("SUPABASE_SERVICE_ROLE_KEY")
	if supabaseURL == "" || supabaseKey == "" {
		logger.Error("missing configuration",
			"need", "NEXT_PUBLIC_SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY")
		os.Exit(1)
	}

	repo := repository.New(supabaseURL, supabaseKey)
	svc := service.New(repo)
	h := handler.New(svc)

	r := mux.NewRouter()
	r.Use(middleware.RequestID, middleware.Logger, middleware.Recover)

	r.HandleFunc("/healthz", h.Health).Methods(http.MethodGet)
	r.HandleFunc("/escrow", h.CreateEscrow).Methods(http.MethodPost)
	r.HandleFunc("/escrow/{id}", h.GetEscrow).Methods(http.MethodGet)
	r.HandleFunc("/escrow/{id}/approve-milestone", h.ApproveMilestone).Methods(http.MethodPost)
	r.HandleFunc("/escrow/{id}/claim-milestone", h.ClaimMilestone).Methods(http.MethodPost)

	port := os.Getenv("PORT")
	if port == "" {
		port = "4001"
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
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
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("shutdown complete")
}
