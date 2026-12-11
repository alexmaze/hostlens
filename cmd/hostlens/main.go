package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/meta"
	"hostlens/internal/node"
	"hostlens/internal/server"
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
)

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to config.yaml")
	modeOverride := flag.String("mode", "", "run mode: hub | agent")
	listenOverride := flag.String("listen", "", "override listen address (hub mode)")
	hubURLOverride := flag.String("hub", "", "override hub URL (agent mode)")
	tokenOverride := flag.String("token", "", "override agent token (agent mode)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("hostlens v%s\n", version.Version)
		os.Exit(0)
	}

	if args := flag.Args(); len(args) > 0 && strings.EqualFold(args[0], "auth") {
		os.Exit(runAuthCLI(*cfgPath, args[1:]))
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if *modeOverride != "" {
		cfg.Mode = strings.ToLower(strings.TrimSpace(*modeOverride))
	}
	if *listenOverride != "" {
		cfg.Listen = *listenOverride
	}
	if *hubURLOverride != "" {
		cfg.Agent.HubURL = *hubURLOverride
	}
	if *tokenOverride != "" {
		cfg.Agent.Token = *tokenOverride
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch cfg.Mode {
	case "agent":
		log.Printf("HostLens Agent v%s starting (hub=%s, caddyfile=%s)", version.Version, cfg.Agent.HubURL, cfg.Caddyfile)
		ag := tunnel.NewAgent(cfg)
		if err := ag.Run(ctx); err != nil && ctx.Err() == nil {
			log.Fatalf("agent error: %v", err)
		}
		log.Println("HostLens Agent stopped.")
	case "hub", "":
		metaStore, err := meta.NewStore(cfg.MetaFile, cfg.LocalNode.ID)
		if err != nil {
			log.Fatalf("init meta store: %v", err)
		}
		nodeStore, err := node.NewStore(cfg.DataDir)
		if err != nil {
			log.Fatalf("init node store: %v", err)
		}

		srv := server.New(cfg, metaStore, nodeStore)
		defer srv.Close()

		httpServer := &http.Server{
			Addr:              cfg.Listen,
			Handler:           srv.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		}

		go func() {
			log.Printf("HostLens Hub v%s listening on http://%s (data=%s, local_node=%v)",
				version.Version, cfg.Listen, cfg.DataDir, cfg.LocalNode.IsEnabled())
			if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Fatalf("server error: %v", err)
			}
		}()

		<-ctx.Done()
		log.Println("shutting down HostLens Hub...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	default:
		log.Fatalf("unknown mode %q (expected hub or agent)", cfg.Mode)
	}
	os.Exit(0)
}
