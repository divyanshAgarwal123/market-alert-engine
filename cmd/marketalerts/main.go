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
	"path/filepath"
	"syscall"
	"time"

	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"
	"github.com/divyanshAgarwal123/market-alert-engine/internal/sources"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("market alert service stopped", "error", err)
		os.Exit(1)
	}
}

func run() (result error) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	dbPath := env("ALERTS_DB", "var/alerts.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		return err
	}
	engine, err := alerts.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, engine.Close()) }()
	key := os.Getenv("TWELVE_DATA_API_KEY")
	rest := sources.NewREST(key, os.Getenv("TWELVE_DATA_REST_URL"))
	live := &sources.Live{Key: key, Endpoint: os.Getenv("TWELVE_DATA_WS_URL"), REST: rest, Engine: engine}
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		live.Run(ctx)
	}()
	newsDone := make(chan struct{})
	go func() { defer close(newsDone); rest.WatchNews(ctx, engine) }()
	defer func() { cancel(); <-workerDone; <-newsDone }()
	api := alerts.API{
		Engine: engine, Daily: rest, Token: os.Getenv("EVAL_TOKEN"),
		FeedStats: func() any {
			requests, throttled := rest.Metrics()
			return map[string]any{
				"configured": key != "", "connected": live.Online.Load(),
				"last_event_age_ms_at_receive": live.SourceAge.Load(), "last_batch_commit_us": live.CommitMicros.Load(),
				"last_received_ms": live.Last.Load(), "rest_requests": requests, "rest_429": throttled,
			}
		},
	}
	server := &http.Server{
		Addr: net.JoinHostPort(env("HOST", "127.0.0.1"), env("PORT", "8080")), Handler: api.Routes(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 35 * time.Second,
		IdleTimeout: 60 * time.Second,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	slog.Info("market alerts listening", "address", listener.Addr().String(), "provider_configured", key != "")
	select {
	case <-ctx.Done():
	case err := <-failed:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
	}
	shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	err = server.Shutdown(shutdown)
	return err
}

func env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}
