package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, err := server.StartServer(ctx, server.ServerConfig{
		Addr:     *addr,
		Token:    *token,
		WebDir:   *webDir,
		TLSCert:  *tlsCert,
		TLSKey:   *tlsKey,
		Insecure: *insecure,
	})
	if err != nil {
		log.Fatalf("[server] %v", err)
	}

	if err := <-srv.Done; err != nil {
		log.Fatalf("[server] listen error: %v", err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
