package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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
	tlsCert := flag.String("tls-cert", os.Getenv("SIDECENTER_TLS_CERT"), "Path to SSL/TLS certificate PEM file (e.g. fullchain.pem)")
	tlsKey := flag.String("tls-key", os.Getenv("SIDECENTER_TLS_KEY"), "Path to SSL/TLS private key PEM file (e.g. privkey.pem)")
	insecure := flag.Bool("insecure", os.Getenv("SIDECENTER_INSECURE") == "1", "Allow running without a formal SSL certificate (uses self-signed TLS and accepts plain HTTP/WS)")
	flag.Parse()

	tlsCfg, err := server.BuildTLSConfig(*tlsCert, *tlsKey, *insecure)
	if err != nil {
		log.Fatalf("[server] %v", err)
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

	listener := server.NewFlexTLSListener(ln, tlsCfg, *insecure && *tlsCert == "")
	if *insecure && *tlsCert == "" {
		log.Printf("[server] SideCenter Hub listening on %s in -insecure mode (self-signed HTTPS/WSS + plain HTTP/WS enabled, auth=%v, web=%s)", *addr, *token != "", absWebDir)
	} else {
		log.Printf("[server] SideCenter Hub listening on %s with strict HTTPS/WSS (cert=%s, auth=%v, web=%s)", *addr, *tlsCert, *token != "", absWebDir)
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
