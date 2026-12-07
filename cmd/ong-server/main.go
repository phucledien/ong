// Command ong-server runs the HTTP API and a co-located worker.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/phucledien/ong/internal/config"
	"github.com/phucledien/ong/internal/host"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ong-server:", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", os.Getenv("ONG_CONFIG"), "YAML config file (optional)")
	addr := flag.String("addr", "", "listen address, overrides config")
	migrate := flag.Bool("migrate", false, "apply database migrations before starting")
	noWorker := flag.Bool("no-worker", false, "serve the API without running the worker")
	flag.Parse()

	cfg, err := config.Load(*configPath, os.LookupEnv)
	if err != nil {
		return err
	}
	if *addr != "" {
		cfg.HTTP.Addr = *addr
	}
	if *noWorker {
		cfg.Runtime.WorkerEnabled = false
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config:\n%w", err)
	}
	log := host.NewLogger(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	app, err := host.Build(ctx, cfg, log, *migrate)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.HTTP.Addr)
	if err != nil {
		app.Pool.Close()
		return err
	}
	return app.Run(ctx, ln)
}
