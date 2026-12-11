package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/modules"
	"github.com/mirceanton/a2a-harness/backend/internal/telemetry"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: harness <api|worker|migrate> [--config FILE] [up|down|status]")
	}
	mode := os.Args[1]
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	file := fs.String("config", "", "YAML configuration file")
	if err := fs.Parse(os.Args[2:]); err != nil {
		return err
	}
	if mode != "api" && mode != "worker" && mode != "migrate" {
		return fmt.Errorf("unknown mode %q", mode)
	}
	c, err := config.Load(*file)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if mode == "migrate" {
		if fs.NArg() != 1 {
			return errors.New("migrate requires up, down, or status")
		}
		return database.Migrate(ctx, c.DatabaseURL, fs.Arg(0))
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	var handler slog.Handler
	if c.Environment == "development" {
		handler = slog.NewTextHandler(os.Stdout, nil)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, nil)
	}
	logger := slog.New(handler)
	shutdown, err := telemetry.Setup(ctx)
	if err != nil {
		return err
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if e := shutdown(sctx); e != nil {
			logger.Error("telemetry shutdown", "error", e)
		}
	}()
	if c.MigrateOnStart(mode) {
		if err = database.Migrate(ctx, c.DatabaseURL, "up"); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	d, err := database.Open(ctx, c.DatabaseURL)
	if err != nil {
		return err
	}
	defer d.Pool.Close()
	jobs := worker.NewRegistry()
	deps := app.Deps{Config: &c, Logger: logger, DB: d, Mode: mode, Jobs: jobs}
	registry := app.NewRegistry(deps)
	if err := registry.Register(ctx, deps, modules.All()); err != nil {
		return err
	}
	// Build the River client from all registered workers/periodic jobs.
	// In api mode this creates an insert-only client; in worker mode the
	// client is started inside the worker Runner.
	if err := jobs.Build(ctx, d.Pool, &worker.Config{}); err != nil {
		return err
	}
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()
	workerDone := make(chan error, 1)
	if mode == "worker" {
		go func() { workerDone <- registry.RunWorkers(workerCtx) }()
	} else {
		workerDone <- nil
	}
	addr := c.APIAddress
	if mode == "worker" {
		addr = c.WorkerAddress
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	s := &http.Server{Addr: addr, Handler: registry.Handler(mode), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, Protocols: protocols}
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	logger.Info("server starting", "mode", mode, "address", addr)
	workerErrors := make(chan error, 1)
	workerFinished := make(chan struct{})
	go func() {
		defer close(workerFinished)
		if e := <-workerDone; e != nil && !errors.Is(e, context.Canceled) {
			workerErrors <- e
		}
	}()
	select {
	case err = <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			cancelWorkers()
			<-workerFinished
			return err
		}
	case err = <-workerErrors:
		cancelWorkers()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = s.Shutdown(shutdownCtx)
		return fmt.Errorf("worker: %w", err)
	case <-ctx.Done():
		cancelWorkers()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err = s.Shutdown(shutdownCtx); err != nil {
			return err
		}
		err = <-done
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		select {
		case <-workerFinished:
		case <-shutdownCtx.Done():
			return fmt.Errorf("worker shutdown: %w", shutdownCtx.Err())
		}
	}
	return nil
}
