package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"time"

	"sc-telemetry-bridge/internal/config"
	"sc-telemetry-bridge/internal/demo"
	"sc-telemetry-bridge/internal/events"
	"sc-telemetry-bridge/internal/server"
	"sc-telemetry-bridge/internal/telemetry"
)

func main() {
	exe, _ := os.Executable()
	cfgPath := flag.String("config", filepath.Join(filepath.Dir(exe), "config.json"), "path to config file")
	demoMode := flag.Bool("demo", false, "run against a built-in fake game instead of Star Citizen")
	flag.Parse()

	debug.SetMemoryLimit(32 << 20)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config %s: %v", *cfgPath, err)
	}
	c := cfg.Get()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	game := cfg.Get
	if *demoMode {
		addr, err := demo.Start(ctx)
		if err != nil {
			log.Fatalf("demo: %v", err)
		}
		game = func() config.Config {
			c := cfg.Get()
			c.GameAddress, c.Passphrase = addr, demo.Passphrase
			return c
		}
		log.Print("Demo mode: using a fake game, not Star Citizen")
	}
	tc := telemetry.New(game)
	hub := events.NewHub()
	tc.OnFrame = hub.OnFrame
	go tc.Run(ctx)

	srv := &http.Server{
		Addr:              net.JoinHostPort(c.Bind, strconv.Itoa(c.Port)),
		Handler:           server.New(cfg, tc, hub),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	log.Printf("SC Telemetry Bridge listening on http://%s (config: %s)", srv.Addr, *cfgPath)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
