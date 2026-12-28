package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	nodeconfig "teon.network/config"
	"teon.network/tradegateway"
)

func main() {
	envFile := os.Getenv("TEON_TRADE_ENV_FILE")
	if envFile == "" {
		envFile = filepath.Join(nodeconfig.ProjectRoot(), ".env.trade")
	}
	if err := nodeconfig.LoadDotEnv(envFile); err != nil {
		exitError("could not load trade environment: %v", err)
	}

	cfg, err := tradegateway.LoadConfig()
	if err != nil {
		exitError("invalid trade gateway configuration: %v", err)
	}
	store, err := tradegateway.NewStore(cfg.DataDir)
	if err != nil {
		exitError("could not initialize trade order store: %v", err)
	}
	if err := store.PruneTerminal(time.Now().UTC().Add(-90 * 24 * time.Hour)); err != nil {
		exitError("could not prune old trade orders: %v", err)
	}
	service, err := tradegateway.NewServer(
		cfg,
		store,
		tradegateway.NewNOWPayments(cfg),
		tradegateway.NewNodeClient(cfg),
	)
	if err != nil {
		exitError("could not initialize trade gateway: %v", err)
	}

	httpServer := &http.Server{
		Addr:              cfg.ListenAddress(),
		Handler:           service.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "trade gateway shutdown warning: %v\n", err)
		}
	}()

	fmt.Println("TEON Trade Gateway")
	fmt.Printf("Listen address: %s\n", cfg.ListenAddress())
	fmt.Printf("Enabled: %t\n", cfg.Enabled)
	fmt.Printf("Order data: %s\n", cfg.DataDir)
	if !cfg.Enabled {
		fmt.Println("Trading is disabled until TEON_TRADE_ENABLED=true and all secrets are configured.")
	}
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		exitError("trade gateway failed: %v", err)
	}
}

func exitError(format string, values ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", values...)
	os.Exit(1)
}
