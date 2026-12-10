//go:build allinone

package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"

	"sidecenter/internal/server"
	"sidecenter/web"
)

var (
	flagServerAddr    *string
	flagServerWebDir  *string
	flagServerTLSCert *string
	flagServerTLSKey  *string
)

func registerEmbeddedServerFlags() {
	flagServerAddr = flag.String("addr", envOr("SIDECENTER_ADDR", ":8090"), "Embedded Hub listen address (e.g. :8090)")
	flagServerWebDir = flag.String("web-dir", os.Getenv("SIDECENTER_WEB_DIR"), "Optional path to Web SPA directory (empty = use embedded web/dist)")
	flagServerTLSCert = flag.String("tls-cert", os.Getenv("SIDECENTER_TLS_CERT"), "Optional path to SSL/TLS certificate PEM file")
	flagServerTLSKey = flag.String("tls-key", os.Getenv("SIDECENTER_TLS_KEY"), "Optional path to SSL/TLS private key PEM file")
}

func startEmbeddedServer(ctx context.Context, token string, insecure bool) (string, bool, func(), error) {
	// If user explicitly passed -hub on CLI, run in client-only mode against that Hub.
	if flagVisited("hub") {
		return "", insecure, func() {}, nil
	}

	var webFS fs.FS
	if *flagServerWebDir == "" {
		var err error
		webFS, err = web.DistFS()
		if err != nil {
			return "", insecure, nil, fmt.Errorf("load embedded web assets: %w", err)
		}
	}

	srv, err := server.StartServer(ctx, server.ServerConfig{
		Addr:     *flagServerAddr,
		Token:    token,
		WebDir:   *flagServerWebDir,
		WebFS:    webFS,
		TLSCert:  *flagServerTLSCert,
		TLSKey:   *flagServerTLSKey,
		Insecure: insecure,
	})
	if err != nil {
		return "", insecure, nil, err
	}

	_, port, err := net.SplitHostPort(srv.Addr)
	if err != nil {
		_ = srv.Close()
		return "", insecure, nil, fmt.Errorf("parse bound server addr %q: %w", srv.Addr, err)
	}

	scheme := "ws"
	effectiveInsecure := insecure
	if srv.HasTLS && !insecure {
		scheme = "wss"
		// Loopback 127.0.0.1 may not match the certificate SAN; skip verify for local self-connection.
		effectiveInsecure = true
	}
	hubWSURL := fmt.Sprintf("%s://127.0.0.1:%s/ws/pc", scheme, port)

	go func() {
		if err := <-srv.Done; err != nil {
			log.Printf("[allinone] embedded server stopped with error: %v", err)
		}
	}()

	return hubWSURL, effectiveInsecure, func() { _ = srv.Close() }, nil
}

func flagVisited(name string) bool {
	visited := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			visited = true
		}
	})
	return visited
}
