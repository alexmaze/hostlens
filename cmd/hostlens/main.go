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
	caFile := flag.String("ca-file", "", "private CA certificate for agent")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.FullString())
		os.Exit(0)
	}

	if args := flag.Args(); len(args) > 0 && strings.EqualFold(args[0], "auth") {
		os.Exit(runAuthCLI(*cfgPath, args[1:]))
	}

	if flag.Arg(0) == "verify-release" {
		if err := verifyRelease(flag.Args()[1:]); err != nil {
			log.Fatal(err)
		}
		return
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
	if *caFile != "" {
		cfg.Agent.CAFile = *caFile
	}
	if flag.Arg(0) == "migrate-agent" {
		if err := migrateAgent(cfg); err != nil {
			log.Fatal(err)
		}
		return
	}
	if flag.Arg(0) == "enroll" {
		code, err := readEnrollment()
		if err != nil {
			log.Fatal(err)
		}
		if err := enroll(cfg, code); err != nil {
			log.Fatal(err)
		}
		if err := enableService(cfg); err != nil {
			log.Fatal(err)
		}
		fmt.Println("注册成功")
		return
	}
	if flag.NArg() > 0 && flag.Arg(0) != "check-config" {
		log.Fatal("unknown command")
	}
	if cfg.Mode == "agent" {
		if _, err := cfg.Agent.TLSConfig(); err != nil {
			log.Fatal(err)
		}
	} else {
		if cfg.PublicURL == "" {
			log.Fatal("请配置 HTTPS public_url")
		}
		roots := cfg.FileManager.AllowedRoots
		if len(roots) == 0 {
			roots = cfg.ScanDirs
		}
		if err := cfg.CheckRoots(roots); err != nil {
			log.Fatal(err)
		}
	}
	if flag.Arg(0) == "check-config" {
		if cfg.Mode == "agent" {
			if _, err := cfg.LoadPolicy(); err != nil {
				log.Fatal(err)
			}
			if _, err := cfg.AgentToken(); err != nil {
				log.Fatal(err)
			}
		} else if cfg.Mode != "hub" {
			log.Fatal("unknown mode")
		}
		fmt.Println("configuration OK")
		return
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
}
