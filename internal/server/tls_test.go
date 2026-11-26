package server

import (
	"crypto/tls"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestBuildTLSConfigValidation(t *testing.T) {
	if _, err := BuildTLSConfig("", "", false); err == nil {
		t.Fatal("expected error when no cert/key provided and insecure=false")
	}
	if _, err := BuildTLSConfig("cert.pem", "", false); err == nil {
		t.Fatal("expected error when only cert is provided")
	}
	if _, err := BuildTLSConfig("", "key.pem", false); err == nil {
		t.Fatal("expected error when only key is provided")
	}
	cfg, err := BuildTLSConfig("", "", true)
	if err != nil {
		t.Fatalf("BuildTLSConfig insecure failed: %v", err)
	}
	if cfg.MinVersion != tls.VersionTLS12 || len(cfg.Certificates) != 1 {
		t.Fatalf("unexpected tls config: minVersion=%v certs=%d", cfg.MinVersion, len(cfg.Certificates))
	}
}

func TestFlexTLSListenerAcceptNotBlockedByIdleClient(t *testing.T) {
	tlsCfg, err := BuildTLSConfig("", "", true)
	if err != nil {
		t.Fatalf("BuildTLSConfig: %v", err)
	}

	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := rawLn.Addr().String()

	flexLn := NewFlexTLSListener(rawLn, tlsCfg, true)
	hub := NewHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", hub.HandleAPIState)
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(flexLn) }()
	defer httpSrv.Close()

	// 1. Open a raw TCP connection that sends zero bytes (simulating idle/slowloris client)
	idleConn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial idle conn: %v", err)
	}
	defer idleConn.Close()

	time.Sleep(50 * time.Millisecond)

	// 2. Normal plain HTTP request must not be blocked by idleConn
	plainClient := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := plainClient.Get("http://" + addr + "/api/state")
	if err != nil {
		t.Fatalf("plain HTTP request was blocked by idle client: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on HTTP, got %d", resp.StatusCode)
	}

	// 3. TLS request on the same FlexTLSListener must also succeed promptly
	tlsClient := &http.Client{
		Timeout: 500 * time.Millisecond,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	tlsResp, err := tlsClient.Get("https://" + addr + "/api/state")
	if err != nil {
		t.Fatalf("HTTPS request failed on FlexTLSListener: %v", err)
	}
	_ = tlsResp.Body.Close()
	if tlsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on HTTPS, got %d", tlsResp.StatusCode)
	}
}

func TestStrictTLSListenerRejectsPlainHTTP(t *testing.T) {
	tlsCfg, err := BuildTLSConfig("", "", true)
	if err != nil {
		t.Fatalf("BuildTLSConfig: %v", err)
	}

	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := rawLn.Addr().String()

	strictLn := NewFlexTLSListener(rawLn, tlsCfg, false)
	hub := NewHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", hub.HandleAPIState)
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(strictLn) }()
	defer httpSrv.Close()

	// Plain HTTP must be rejected by strict TLS listener (either transport error or 400 Bad Request from Go's HTTPS server)
	plainClient := &http.Client{Timeout: 500 * time.Millisecond}
	if resp, err := plainClient.Get("http://" + addr + "/api/state"); err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected plain HTTP request to be rejected on strict TLS listener, got status %d", resp.StatusCode)
		}
	}

	// HTTPS must succeed
	tlsClient := &http.Client{
		Timeout: 500 * time.Millisecond,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	tlsResp, err := tlsClient.Get("https://" + addr + "/api/state")
	if err != nil {
		t.Fatalf("HTTPS request failed on strict TLS listener: %v", err)
	}
	_ = tlsResp.Body.Close()
	if tlsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on HTTPS, got %d", tlsResp.StatusCode)
	}
}
