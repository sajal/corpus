package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// Fallback tzdata: the timezone timeline depends on time.LoadLocation,
	// which prefers the OS zoneinfo database but falls back to this embedded
	// copy on hosts that have none installed.
	_ "time/tzdata"

	"github.com/sajal/corpus/internal/core"
	"github.com/sajal/corpus/internal/mcp"
	"github.com/sajal/corpus/internal/store"
	"github.com/sajal/corpus/internal/timeline"
	"github.com/sajal/corpus/internal/web"
)

// version is stamped by the Makefile via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)

	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}

	switch cmd {
	case "serve":
		if err := serve(args); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: corpus [serve] [-config corpus.toml]\n")
		os.Exit(2)
	}
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	configPath := fs.String("config", "corpus.toml", "path to config file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	log.Printf("corpus %s starting", version)

	cfg, err := core.LoadConfig(*configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w\n(copy corpus.example.toml to %s and edit it)", err, *configPath)
		}
		return err
	}

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	tl, err := timeline.New(st, cfg.Timezone)
	if err != nil {
		return err
	}

	var servers []*http.Server
	errc := make(chan error, 2)

	if cfg.Server.WebListen != "" {
		srv := &http.Server{Addr: cfg.Server.WebListen, Handler: web.NewHandler(tl)}
		servers = append(servers, srv)
		go func() {
			log.Printf("web: listening on http://%s", srv.Addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("web: %w", err)
			}
		}()
	}

	if cfg.Server.MCPListen != "" {
		handler, err := mcp.NewHandler(tl, cfg.Server.BearerToken)
		if err != nil {
			return err
		}
		srv := &http.Server{Addr: cfg.Server.MCPListen, Handler: handler}
		servers = append(servers, srv)
		go func() {
			log.Printf("mcp: listening on http://%s (bearer auth)", srv.Addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("mcp: %w", err)
			}
		}()
	}

	if len(servers) == 0 {
		return fmt.Errorf("nothing to serve: both server.web_listen and server.mcp_listen are empty")
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errc:
		return err
	case sig := <-stop:
		log.Printf("received %s, shutting down", sig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}
	return nil
}
