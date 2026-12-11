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
	"syscall"
	"time"

	"github.com/PSN-Reborn/PSNserver/internal/config"
	"github.com/PSN-Reborn/PSNserver/internal/database"
	"github.com/PSN-Reborn/PSNserver/internal/server"
)

func main() {
	var level slog.Level
	if value := os.Getenv("PSN_LOG_LEVEL"); value != "" {
		if err := level.UnmarshalText([]byte(value)); err != nil {
			fmt.Fprintln(os.Stderr, "invalid PSN_LOG_LEVEL")
			os.Exit(1)
		}
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	if err := run(logger); err != nil {
		logger.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	if len(os.Args) > 2 || (len(os.Args) == 2 && os.Args[1] != "migrate") {
		return errors.New("usage: psnserver [migrate]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := database.Open(startup, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if len(os.Args) == 2 {
		if err := database.Migrate(startup, db); err != nil {
			return err
		}
		logger.Info("migrations applied")
		return nil
	}
	if err := database.CheckSchema(startup, db); err != nil {
		return err
	}
	handler, err := server.New(ctx, db, cfg, logger)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen failed; check address and port availability: %w", err)
	}
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute}
	result := make(chan error, 1)
	defer listener.Close()
	go func() {
		if cfg.TLSCertPath != "" {
			result <- httpServer.ServeTLS(listener, cfg.TLSCertPath, cfg.TLSKeyPath)
			return
		}
		result <- httpServer.Serve(listener)
	}()
	logger.Info("server listening", "address", listener.Addr().String())
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
	}
	shutdown, finish := context.WithTimeout(context.Background(), 10*time.Second)
	defer finish()
	if err := httpServer.Shutdown(shutdown); err != nil {
		if closeErr := httpServer.Close(); closeErr != nil {
			logger.Error("close failed", "error", closeErr)
		}
		return err
	}
	logger.Info("server stopped")
	return nil
}
