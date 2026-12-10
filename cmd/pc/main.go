package main

import (
	"context"
	"flag"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"sidecenter/internal/pc"
)

var (
	// Overridden at build time via -ldflags "-X main.DefaultHubURL=... -X main.DefaultToken=..."
	DefaultHubURL = "ws://127.0.0.1:8090/ws/pc"
	DefaultToken  = ""
)

func main() {
	hubURL := flag.String("hub", envOr("SIDECENTER_HUB", DefaultHubURL), "Hub WebSocket URL")
	token := flag.String("token", envOr("SIDECENTER_TOKEN", DefaultToken), "Optional shared auth token")
	insecure := flag.Bool("insecure", os.Getenv("SIDECENTER_INSECURE") == "1", "Skip TLS certificate verification when connecting to Hub")
	noTray := flag.Bool("no-tray", false, "Disable system tray icon (headless console mode)")
	registerEmbeddedServerFlags()
	flag.Parse()

	logPath := setupLogging(*noTray)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	effectiveHubURL := *hubURL
	effectiveInsecure := *insecure
	embeddedHubURL, embInsecure, stopServer, err := startEmbeddedServer(ctx, *token, *insecure)
	if err != nil {
		log.Fatalf("[pc] failed to start embedded server: %v", err)
	}
	defer stopServer()
	if embeddedHubURL != "" {
		effectiveHubURL = embeddedHubURL
		effectiveInsecure = embInsecure
	}

	agent := pc.NewAgent(effectiveHubURL, *token, effectiveInsecure)
	log.Printf("[pc] starting SideCenter PC Agent -> %s", effectiveHubURL)

	if *noTray {
		if err := agent.Run(ctx); err != nil && err != context.Canceled {
			log.Fatalf("[pc] fatal: %v", err)
		}
		return
	}

	agentDone := make(chan struct{})
	webURL := deriveWebURL(effectiveHubURL, *token)
	runWithTray(ctx, stop, agentDone, webURL, logPath, func(setStatus func(bool)) {
		agent.SetStatusCallback(setStatus)
		go func() {
			defer close(agentDone)
			if err := agent.Run(ctx); err != nil && err != context.Canceled {
				log.Printf("[pc] agent stopped: %v", err)
			}
		}()
	})
	stop()
	select {
	case <-agentDone:
	case <-time.After(2 * time.Second):
		log.Printf("[pc] timed out waiting for agent shutdown")
	}
	log.Printf("[pc] SideCenter PC Agent exited cleanly")
}

func setupLogging(consoleOnly bool) string {
	if consoleOnly {
		return ""
	}
	logPath := filepath.Join(os.TempDir(), "sidecenter-pc.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return ""
	}
	log.SetOutput(f)
	return logPath
}

func deriveWebURL(hubWSURL, token string) string {
	u, err := url.Parse(hubWSURL)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "wss":
		u.Scheme = "https"
	default:
		u.Scheme = "http"
	}
	u.Path = "/"
	u.RawQuery = ""
	if token != "" {
		q := url.Values{}
		q.Set("token", token)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
