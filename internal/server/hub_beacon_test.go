package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"sidecenter/pkg/protocol"
)

func TestHandleDisplayWS_BeaconMode(t *testing.T) {
	hub := NewHub()
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/display", hub.HandleDisplayWS)
	mux.HandleFunc("/ws/pc", hub.HandlePCWS)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http")

	beaconConn, _, err := websocket.DefaultDialer.Dial(wsBase+"/ws/display?beacon=true", nil)
	if err != nil {
		t.Fatalf("dial beacon: %v", err)
	}
	defer beaconConn.Close()

	// Initial pc_status should be false and beacon should NOT count as an active display.
	_ = beaconConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var msg protocol.Message
	if err := beaconConn.ReadJSON(&msg); err != nil {
		t.Fatalf("read initial beacon msg: %v", err)
	}
	if msg.Type != protocol.TypePCStatus {
		t.Fatalf("expected %q, got %q", protocol.TypePCStatus, msg.Type)
	}
	var st protocol.PCStatus
	if err := json.Unmarshal(msg.Payload, &st); err != nil {
		t.Fatalf("unmarshal pc_status: %v", err)
	}
	if st.Connected {
		t.Fatalf("expected initial pc connected=false")
	}
	if hub.HasDisplays() {
		t.Fatalf("beacon connection must not count as active display")
	}

	// Connect PC -> beacon should receive connected=true.
	pcConn, _, err := websocket.DefaultDialer.Dial(wsBase+"/ws/pc", nil)
	if err != nil {
		t.Fatalf("dial pc: %v", err)
	}

	_ = beaconConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := beaconConn.ReadJSON(&msg); err != nil {
		t.Fatalf("read pc connect msg: %v", err)
	}
	if msg.Type != protocol.TypePCStatus {
		t.Fatalf("expected %q, got %q", protocol.TypePCStatus, msg.Type)
	}
	if err := json.Unmarshal(msg.Payload, &st); err != nil || !st.Connected {
		t.Fatalf("expected connected=true, got %+v (err=%v)", st, err)
	}

	// State update should NOT be delivered to beacon; closing PC should deliver connected=false.
	hub.SetState("perf-monitor", map[string]int{"cpu": 42})
	_ = pcConn.Close()

	_ = beaconConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := beaconConn.ReadJSON(&msg); err != nil {
		t.Fatalf("read pc disconnect msg: %v", err)
	}
	if msg.Type != protocol.TypePCStatus {
		t.Fatalf("expected %q (not state_update), got %q", protocol.TypePCStatus, msg.Type)
	}
	if err := json.Unmarshal(msg.Payload, &st); err != nil || st.Connected {
		t.Fatalf("expected connected=false, got %+v (err=%v)", st, err)
	}
}
