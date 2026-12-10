//go:build windows

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestOverlayStubWS_ExitsOnCloseAndHandlesPing(t *testing.T) {
	pongCh := make(chan string, 1)
	subprotoCh := make(chan string, 1)

	upgrader := websocket.Upgrader{
		Subprotocols: []string{overlaySubprotocol},
		CheckOrigin:  func(*http.Request) bool { return true },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		subprotoCh <- conn.Subprotocol()
		conn.SetPongHandler(func(appData string) error {
			select {
			case pongCh <- appData:
			default:
			}
			return nil
		})

		// Read loop so gorilla/websocket processes client Pong & Close frames.
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()

		// Send normal overlay frames (must NOT exit).
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"cmd":"members","members":[{"name":"A"}]}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"cmd":"visible","visible":false}`))
		// Send Ping and wait for client Pong.
		_ = conn.WriteControl(websocket.PingMessage, []byte("hb"), time.Now().Add(time.Second))

		select {
		case <-pongCh:
		case <-time.After(2 * time.Second):
			t.Errorf("timed out waiting for Pong from overlay stub")
		}

		// Close WebSocket cleanly -> stub must exit immediately.
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"),
			time.Now().Add(time.Second),
		)
		<-readDone
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, br, err := dialWebSocket(wsURL, overlaySubprotocol, 2*time.Second)
	if err != nil {
		t.Fatalf("dialWebSocket failed: %v", err)
	}
	defer conn.Close()

	if sp := <-subprotoCh; sp != overlaySubprotocol {
		t.Fatalf("expected subprotocol %q, got %q", overlaySubprotocol, sp)
	}

	done := make(chan error, 1)
	go func() {
		done <- serveWebSocketUntilClose(conn, br)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected clean nil return on Close frame, got: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("serveWebSocketUntilClose did not exit after server Close frame")
	}
}

func TestOverlayStubWS_ExitsOnAbruptDisconnect(t *testing.T) {
	upgrader := websocket.Upgrader{
		Subprotocols: []string{overlaySubprotocol},
		CheckOrigin:  func(*http.Request) bool { return true },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		// Abruptly drop TCP without Close frame.
		_ = conn.UnderlyingConn().Close()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, br, err := dialWebSocket(wsURL, overlaySubprotocol, 2*time.Second)
	if err != nil {
		t.Fatalf("dialWebSocket failed: %v", err)
	}
	defer conn.Close()

	done := make(chan error, 1)
	go func() {
		done <- serveWebSocketUntilClose(conn, br)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("serveWebSocketUntilClose did not exit after abrupt TCP disconnect")
	}
}

func TestOverlayStubWS_ExitsWhenUnreachable(t *testing.T) {
	stop := make(chan struct{})
	// Use a closed ephemeral port.
	srv := httptest.NewServer(http.NotFoundHandler())
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	srv.Close()

	start := time.Now()
	_, _, err := dialWithRetry(wsURL, overlaySubprotocol, stop)
	if err == nil {
		t.Fatalf("expected error dialing closed server")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("dialWithRetry took too long (%s)", time.Since(start))
	}
}
