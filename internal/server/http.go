package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ServerConfig configures an embedded or standalone SideCenter Hub HTTP/WS server.
type ServerConfig struct {
	Addr     string
	Token    string
	WebDir   string // Optional filesystem path to web/dist; takes precedence over WebFS when non-empty.
	WebFS    fs.FS  // Optional embedded web/dist filesystem.
	TLSCert  string
	TLSKey   string
	Insecure bool
}

// RunningServer represents an active SideCenter Hub server instance.
type RunningServer struct {
	Addr   string
	HasTLS bool
	Done   <-chan error
	srv    *http.Server
}

// Close immediately closes the underlying HTTP server.
func (r *RunningServer) Close() error {
	if r == nil || r.srv == nil {
		return nil
	}
	return r.srv.Close()
}

// StartServer binds the listener, starts Hub plugins, and serves HTTP/WS until ctx is canceled.
func StartServer(ctx context.Context, cfg ServerConfig) (*RunningServer, error) {
	hasTLS := cfg.TLSCert != "" || cfg.TLSKey != ""
	var tlsCfg *tls.Config
	if hasTLS {
		var err error
		tlsCfg, err = BuildTLSConfig(cfg.TLSCert, cfg.TLSKey, false)
		if err != nil {
			return nil, err
		}
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("listen %s failed: %w", cfg.Addr, err)
	}

	hub := NewHub()
	hub.StartPlugins(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/ws/pc", hub.HandlePCWS)
	mux.HandleFunc("/ws/display", hub.HandleDisplayWS)
	mux.HandleFunc("/api/state", hub.HandleAPIState)
	mux.HandleFunc("/api/action", hub.HandleAPIAction)
	mux.HandleFunc("/api/notify", hub.HandleAPINotify)

	var webRoot fs.FS
	webDesc := "embedded"
	if cfg.WebDir != "" {
		absWebDir, _ := filepath.Abs(cfg.WebDir)
		webRoot = os.DirFS(absWebDir)
		webDesc = absWebDir
	} else if cfg.WebFS != nil {
		webRoot = cfg.WebFS
	}
	mux.HandleFunc("/", spaHandler(webRoot))

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: AuthMiddleware(cfg.Token, mux),
	}

	var listener net.Listener = ln
	if hasTLS {
		listener = NewFlexTLSListener(ln, tlsCfg, cfg.Insecure)
		if cfg.Insecure {
			log.Printf("[server] SideCenter Hub listening on %s (HTTPS/WSS + plain HTTP/WS, cert=%s, auth=%v, web=%s)", ln.Addr().String(), cfg.TLSCert, cfg.Token != "", webDesc)
		} else {
			log.Printf("[server] SideCenter Hub listening on %s with strict HTTPS/WSS (cert=%s, auth=%v, web=%s)", ln.Addr().String(), cfg.TLSCert, cfg.Token != "", webDesc)
		}
	} else {
		log.Printf("[server] SideCenter Hub listening on %s (plain HTTP/WS, auth=%v, web=%s)", ln.Addr().String(), cfg.Token != "", webDesc)
	}

	go func() {
		<-ctx.Done()
		log.Printf("[server] shutting down...")
		_ = srv.Close()
	}()

	done := make(chan error, 1)
	go func() {
		err := srv.Serve(listener)
		if err != nil && err != http.ErrServerClosed {
			done <- err
		}
		close(done)
	}()

	return &RunningServer{
		Addr:   ln.Addr().String(),
		HasTLS: hasTLS,
		Done:   done,
		srv:    srv,
	}, nil
}

func spaHandler(root fs.FS) http.HandlerFunc {
	var fileServer http.Handler
	if root != nil {
		fileServer = http.FileServer(http.FS(root))
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if root == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<h2>SideCenter Hub</h2><p>Web UI not built yet. Run <code>bun run build</code> in <code>web/</code>.</p>`))
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if clean != "/" {
			rel := strings.TrimPrefix(clean, "/")
			if info, err := fs.Stat(root, rel); err == nil && !info.IsDir() {
				if strings.HasPrefix(clean, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		data, err := fs.ReadFile(root, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<h2>SideCenter Hub</h2><p>Web UI not built yet. Run <code>bun run build</code> in <code>web/</code>.</p>`))
			return
		}
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	}
}
