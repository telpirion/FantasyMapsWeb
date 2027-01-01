package main

import (
	"context"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	cfg := LoadConfig()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	predictor := NewGridPredictor(cfg)

	var (
		store MapStore
		err   error
	)
	if cfg.StorageMode == "gcp" {
		gcpStore, gcpErr := NewGCPMapStore(ctx, cfg)
		if gcpErr != nil {
			log.Fatalf("Failed to initialize GCP map store: %v", gcpErr)
		}
		defer gcpStore.Close()
		store = gcpStore
	} else {
		store, err = NewLocalMapStore(cfg.LocalDataDir, predictor)
		if err != nil {
			log.Fatalf("Failed to initialize local map store (%s): %v", cfg.LocalDataDir, err)
		}
	}

	app := NewApp(cfg, store, predictor)
	srv := &http.Server{
		Addr:              cfg.ListenAddr(),
		Handler:           app.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf(
			"Fantasy Maps Web listening on http://%s (storage=%s, predictor=%s)",
			cfg.ListenAddr(),
			store.Mode(),
			predictor.Name(),
		)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("Shutting down Fantasy Maps Web...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
