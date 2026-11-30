package main

import (
	"context"
	"crypto/tls"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"sidecenter/internal/server"
)

var (
	// Overridden at build time via -ldflags "-X main.DefaultToken=..."
	DefaultToken = ""
)

func main() {
	addr := flag.String("addr", envOr("SIDECENTER_ADDR", ":8090"), "Listen address (e.g. :8090)")
	token := flag.String("token", envOr("SIDECENTER_TOKEN", DefaultToken), "Optional shared auth token (empty = disabled)")
	webDir := flag.String("web-dir", envOr("SIDECENTER_WEB_DIR", "web/dist"), "Path to built Web SPA directory")
	tlsCert := flag.String("tls-cert", os.Getenv("SIDECENTER_TLS_CERT"), "Optional path to SSL/TLS certificate PEM file (enables HTTPS/WSS when paired with -tls-key)")
	tlsKey := flag.String("tls-key", os.Getenv("SIDECENTER_TLS_KEY"), "Optional path to SSL/TLS private key PEM file (enables HTTPS/WSS when paired with -tls-cert)")
	insecure := flag.Bool("insecure", os.Getenv("SIDECENTER_INSECURE") == "1", "When TLS cert/key are configured, also accept plain HTTP/WS on the same port")
	flag.Parse()

	hasTLS := *tlsCert != "" || *tlsKey != ""
	var tlsCfg *tls.Config
	if hasTLS {
		var err error
		tlsCfg, err = server.BuildTLSConfig(*tlsCert, *tlsKey, false)
		if err != nil {
			log.Fatalf("[server] %v", err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hub := server.NewHub()
	hub.StartPlugins(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/ws/pc", hub.HandlePCWS)
	mux.HandleFunc("/ws/display", hub.HandleDisplayWS)
	mux.HandleFunc("/api/state", hub.HandleAPIState)
	mux.HandleFunc("/api/action", hub.HandleAPIAction)
	mux.HandleFunc("/api/notify", hub.HandleAPINotify)

	// Serve modern Web SPA from webDir, with fallback to index.html.
	absWebDir, _ := filepath.Abs(*webDir)
	fs := http.FileServer(http.Dir(absWebDir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			candidate := filepath.Join(absWebDir, filepath.Clean(r.URL.Path))
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				if strings.HasPrefix(r.URL.Path, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fs.ServeHTTP(w, r)
				return
			}
		}
		indexPath := filepath.Join(absWebDir, "index.html")
		if _, err := os.Stat(indexPath); err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<h2>SideCenter Hub</h2><p>Web UI not built yet. Run <code>bun run build</code> in <code>web/</code>.</p>`))
			return
		}
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		http.ServeFile(w, r, indexPath)
	})

	handler := server.AuthMiddleware(*token, mux)
	srv := &http.Server{
		Addr:    *addr,
		Handler: handler,
	}

	go func() {
		<-ctx.Done()
		log.Printf("[server] shutting down...")
		_ = srv.Close()
	}()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("[server] listen %s failed: %v", *addr, err)
	}

	var listener net.Listener = ln
	if hasTLS {
		listener = server.NewFlexTLSListener(ln, tlsCfg, *insecure)
		if *insecure {
			log.Printf("[server] SideCenter Hub listening on %s (HTTPS/WSS + plain HTTP/WS, cert=%s, auth=%v, web=%s)", *addr, *tlsCert, *token != "", absWebDir)
		} else {
			log.Printf("[server] SideCenter Hub listening on %s with strict HTTPS/WSS (cert=%s, auth=%v, web=%s)", *addr, *tlsCert, *token != "", absWebDir)
		}
	} else {
		log.Printf("[server] SideCenter Hub listening on %s (plain HTTP/WS, auth=%v, web=%s)", *addr, *token != "", absWebDir)
	}

	if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[server] listen error: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
