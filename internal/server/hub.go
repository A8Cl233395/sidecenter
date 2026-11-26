package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"sidecenter/pkg/plugin"
	"sidecenter/pkg/protocol"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  16 * 1024,
	WriteBufferSize: 16 * 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type wsClient struct {
	conn *websocket.Conn
	send chan []byte
}

func newWSClient(conn *websocket.Conn) *wsClient {
	return &wsClient{
		conn: conn,
		send: make(chan []byte, 64),
	}
}

func (c *wsClient) writeLoop() {
	ticker := time.NewTicker(protocol.WSPingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *wsClient) sendMsg(m protocol.Message) bool {
	b, err := json.Marshal(m)
	if err != nil {
		return false
	}
	select {
	case c.send <- b:
		return true
	default:
		return false
	}
}

type pendingAction struct {
	ch chan protocol.Message
}

// Hub is the central state store, PC Agent bridge, and Display broadcaster.
type Hub struct {
	mu        sync.RWMutex
	states    map[string]json.RawMessage
	pc        *wsClient
	displays  map[*wsClient]struct{}
	beacons   map[*wsClient]struct{}
	displayCh chan struct{}

	pendingMu sync.Mutex
	pending   map[string]*pendingAction
	reqSeq    atomic.Uint64
}

func NewHub() *Hub {
	return &Hub{
		states:    make(map[string]json.RawMessage),
		displays:  make(map[*wsClient]struct{}),
		beacons:   make(map[*wsClient]struct{}),
		displayCh: make(chan struct{}),
		pending:   make(map[string]*pendingAction),
	}
}

// HasDisplays reports whether at least one Web Display is currently connected.
func (h *Hub) HasDisplays() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.displays) > 0
}

// WaitDisplays blocks until at least one Web Display is connected (returning true)
// or ctx is cancelled (returning false).
func (h *Hub) WaitDisplays(ctx context.Context) bool {
	for {
		h.mu.RLock()
		if len(h.displays) > 0 {
			h.mu.RUnlock()
			return true
		}
		ch := h.displayCh
		h.mu.RUnlock()

		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}

// StartPlugins initializes all compile-time registered Server plugins.
func (h *Hub) StartPlugins(ctx context.Context) {
	for _, p := range plugin.AllServer() {
		p := p
		sctx := &serverPluginCtx{hub: h, pluginID: p.ID()}
		log.Printf("[hub] starting server plugin: %s", p.ID())
		go func() {
			if err := p.Start(ctx, sctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("[hub] server plugin %s exited with error: %v", p.ID(), err)
			}
		}()
	}
}

// Snapshot returns the current cached state of all plugins and PC connection status.
func (h *Hub) Snapshot() protocol.StateSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	copied := make(map[string]json.RawMessage, len(h.states))
	for k, v := range h.states {
		cp := make(json.RawMessage, len(v))
		copy(cp, v)
		copied[k] = cp
	}
	return protocol.StateSnapshot{
		PCConnected: h.pc != nil,
		States:      copied,
	}
}

// SetState updates cached state for pluginID and broadcasts to all connected Display clients.
func (h *Hub) SetState(pluginID string, state any) {
	raw := protocol.MustMarshal(state)
	h.mu.Lock()
	h.states[pluginID] = raw
	displays := make([]*wsClient, 0, len(h.displays))
	for d := range h.displays {
		displays = append(displays, d)
	}
	h.mu.Unlock()

	msg := protocol.Message{
		Type:      protocol.TypeStateUpdate,
		Plugin:    pluginID,
		Payload:   raw,
		Timestamp: time.Now().UnixMilli(),
	}
	for _, d := range displays {
		d.sendMsg(msg)
	}
}

// BroadcastNotify sends a popup notification to all connected Display clients and returns its ID.
func (h *Hub) BroadcastNotify(n protocol.Notification) string {
	if n.Timestamp == 0 {
		n.Timestamp = time.Now().UnixMilli()
	}
	if n.ID == "" {
		n.ID = fmt.Sprintf("ntf-%d", h.reqSeq.Add(1))
	}

	h.mu.RLock()
	displays := make([]*wsClient, 0, len(h.displays))
	for d := range h.displays {
		displays = append(displays, d)
	}
	h.mu.RUnlock()

	msg := protocol.Message{
		Type:      protocol.TypeNotify,
		Plugin:    n.Plugin,
		Payload:   protocol.MustMarshal(n),
		Timestamp: n.Timestamp,
	}
	for _, d := range displays {
		d.sendMsg(msg)
	}
	return n.ID
}

// BroadcastNotifyDismiss tells all connected Display clients to close a notification by ID.
func (h *Hub) BroadcastNotifyDismiss(id string) {
	if id == "" {
		return
	}
	h.mu.RLock()
	displays := make([]*wsClient, 0, len(h.displays))
	for d := range h.displays {
		displays = append(displays, d)
	}
	h.mu.RUnlock()

	msg := protocol.Message{
		Type:      protocol.TypeNotifyDismiss,
		Payload:   protocol.MustMarshal(protocol.NotifyDismiss{ID: id}),
		Timestamp: time.Now().UnixMilli(),
	}
	for _, d := range displays {
		d.sendMsg(msg)
	}
}

// GetState returns the cached raw JSON state for pluginID.
func (h *Hub) GetState(pluginID string) (json.RawMessage, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	v, ok := h.states[pluginID]
	if !ok {
		return nil, false
	}
	cp := make(json.RawMessage, len(v))
	copy(cp, v)
	return cp, true
}

// InvokeAction executes an action via a ServerPlugin (if handled) or routes it to the PC Agent.
func (h *Hub) InvokeAction(ctx context.Context, pluginID, action string, payload json.RawMessage) (json.RawMessage, error) {
	if sp, ok := plugin.GetServer(pluginID); ok {
		handled, res, err := sp.HandleAction(ctx, action, payload)
		if handled {
			if err != nil {
				return nil, err
			}
			return protocol.MustMarshal(res), nil
		}
	}
	return h.InvokePC(ctx, pluginID, action, payload)
}

// InvokePC forwards an action directly to the connected PC Agent and waits for its response.
func (h *Hub) InvokePC(ctx context.Context, pluginID, action string, payload json.RawMessage) (json.RawMessage, error) {
	h.mu.RLock()
	pc := h.pc
	h.mu.RUnlock()
	if pc == nil {
		return nil, errors.New("PC agent is offline")
	}

	reqID := fmt.Sprintf("req-%d", h.reqSeq.Add(1))
	pa := &pendingAction{ch: make(chan protocol.Message, 1)}

	h.pendingMu.Lock()
	h.pending[reqID] = pa
	h.pendingMu.Unlock()

	defer func() {
		h.pendingMu.Lock()
		delete(h.pending, reqID)
		h.pendingMu.Unlock()
	}()

	ok := pc.sendMsg(protocol.Message{
		Type:      protocol.TypeActionRequest,
		RequestID: reqID,
		Plugin:    pluginID,
		Action:    action,
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	})
	if !ok {
		return nil, errors.New("failed to send action to PC agent")
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	select {
	case res := <-pa.ch:
		if !res.OK {
			if res.Error == "" {
				return nil, errors.New("action failed on PC")
			}
			return nil, errors.New(res.Error)
		}
		return res.Payload, nil
	case <-timeoutCtx.Done():
		return nil, fmt.Errorf("action timed out: %w", timeoutCtx.Err())
	}
}

// HandlePCWS handles WebSocket connections from the PC Agent.
func (h *Hub) HandlePCWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[hub] pc ws upgrade error: %v", err)
		return
	}
	client := newWSClient(conn)
	go client.writeLoop()

	h.mu.Lock()
	if h.pc != nil {
		close(h.pc.send)
	}
	h.pc = client
	hasDisplays := len(h.displays) > 0
	h.mu.Unlock()

	log.Printf("[hub] PC agent connected (%s, displays=%v)", r.RemoteAddr, hasDisplays)
	client.sendMsg(protocol.Message{
		Type:      protocol.TypeDisplayActive,
		Payload:   protocol.MustMarshal(protocol.DisplayActive{Active: hasDisplays}),
		Timestamp: time.Now().UnixMilli(),
	})
	h.broadcastPCStatus()

	defer func() {
		h.mu.Lock()
		if h.pc == client {
			h.pc = nil
		}
		h.mu.Unlock()
		close(client.send)
		log.Printf("[hub] PC agent disconnected (%s)", r.RemoteAddr)
		h.broadcastPCStatus()
	}()

	conn.SetReadLimit(4 * 1024 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	})
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			log.Printf("[hub] invalid message from PC: %v", err)
			continue
		}
		h.handlePCMessage(r.Context(), msg)
	}
}

func (h *Hub) handlePCMessage(ctx context.Context, msg protocol.Message) {
	switch msg.Type {
	case protocol.TypeStateUpdate:
		if msg.Plugin == "" {
			return
		}
		stateToStore := any(msg.Payload)
		if sp, ok := plugin.GetServer(msg.Plugin); ok {
			if enriched, replaced := sp.OnPCState(ctx, msg.Payload); replaced {
				stateToStore = enriched
			}
		}
		h.SetState(msg.Plugin, stateToStore)
	case protocol.TypeNotify:
		var n protocol.Notification
		if err := json.Unmarshal(msg.Payload, &n); err == nil {
			if n.Plugin == "" {
				n.Plugin = msg.Plugin
			}
			h.BroadcastNotify(n)
		}
	case protocol.TypeNotifyDismiss:
		var d protocol.NotifyDismiss
		if err := json.Unmarshal(msg.Payload, &d); err == nil && d.ID != "" {
			h.BroadcastNotifyDismiss(d.ID)
		}
	case protocol.TypeActionResult:
		h.pendingMu.Lock()
		pa, ok := h.pending[msg.RequestID]
		h.pendingMu.Unlock()
		if ok {
			select {
			case pa.ch <- msg:
			default:
			}
		}
	}
}

func (h *Hub) broadcastPCStatus() {
	h.mu.RLock()
	status := protocol.PCStatus{
		Connected: h.pc != nil,
	}
	recipients := make([]*wsClient, 0, len(h.displays)+len(h.beacons))
	for d := range h.displays {
		recipients = append(recipients, d)
	}
	for b := range h.beacons {
		recipients = append(recipients, b)
	}
	h.mu.RUnlock()

	msg := protocol.Message{
		Type:      protocol.TypePCStatus,
		Payload:   protocol.MustMarshal(status),
		Timestamp: time.Now().UnixMilli(),
	}
	for _, r := range recipients {
		r.sendMsg(msg)
	}
}

func (h *Hub) handleBeaconWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[hub] beacon ws upgrade error: %v", err)
		return
	}
	client := newWSClient(conn)
	go client.writeLoop()

	h.mu.Lock()
	h.beacons[client] = struct{}{}
	pcConnected := h.pc != nil
	h.mu.Unlock()

	log.Printf("[hub] beacon connected (%s, pc=%v)", r.RemoteAddr, pcConnected)
	client.sendMsg(protocol.Message{
		Type:      protocol.TypePCStatus,
		Payload:   protocol.MustMarshal(protocol.PCStatus{Connected: pcConnected}),
		Timestamp: time.Now().UnixMilli(),
	})

	defer func() {
		h.mu.Lock()
		delete(h.beacons, client)
		h.mu.Unlock()
		close(client.send)
		log.Printf("[hub] beacon disconnected (%s)", r.RemoteAddr)
	}()

	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	})
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

// HandleDisplayWS handles WebSocket connections from modern Web Display clients.
// When ?beacon=true (or ?beacon=1) is set, the connection only receives pc_status
// updates and does not count as an active display.
func (h *Hub) HandleDisplayWS(w http.ResponseWriter, r *http.Request) {
	if q := r.URL.Query().Get("beacon"); q == "true" || q == "1" {
		h.handleBeaconWS(w, r)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[hub] display ws upgrade error: %v", err)
		return
	}
	client := newWSClient(conn)
	go client.writeLoop()

	h.mu.Lock()
	wasEmpty := len(h.displays) == 0
	h.displays[client] = struct{}{}
	if wasEmpty {
		close(h.displayCh)
		h.displayCh = make(chan struct{})
	}
	pcOnJoin := h.pc
	h.mu.Unlock()

	log.Printf("[hub] display connected (%s)", r.RemoteAddr)
	if wasEmpty && pcOnJoin != nil {
		pcOnJoin.sendMsg(protocol.Message{
			Type:      protocol.TypeDisplayActive,
			Payload:   protocol.MustMarshal(protocol.DisplayActive{Active: true}),
			Timestamp: time.Now().UnixMilli(),
		})
	}

	// Send initial full snapshot immediately.
	snap := h.Snapshot()
	client.sendMsg(protocol.Message{
		Type:      protocol.TypeStateSnapshot,
		Payload:   protocol.MustMarshal(snap),
		Timestamp: time.Now().UnixMilli(),
	})

	defer func() {
		h.mu.Lock()
		delete(h.displays, client)
		nowEmpty := len(h.displays) == 0
		if nowEmpty {
			close(h.displayCh)
			h.displayCh = make(chan struct{})
		}
		pcOnLeave := h.pc
		h.mu.Unlock()
		close(client.send)
		log.Printf("[hub] display disconnected (%s)", r.RemoteAddr)
		if nowEmpty && pcOnLeave != nil {
			pcOnLeave.sendMsg(protocol.Message{
				Type:      protocol.TypeDisplayActive,
				Payload:   protocol.MustMarshal(protocol.DisplayActive{Active: false}),
				Timestamp: time.Now().UnixMilli(),
			})
		}
	}()

	conn.SetReadLimit(1 * 1024 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	})
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case protocol.TypeActionRequest:
			go func(m protocol.Message) {
				res, err := h.InvokeAction(context.Background(), m.Plugin, m.Action, m.Payload)
				reply := protocol.Message{
					Type:      protocol.TypeActionResult,
					RequestID: m.RequestID,
					Plugin:    m.Plugin,
					Action:    m.Action,
					Timestamp: time.Now().UnixMilli(),
				}
				if err != nil {
					reply.OK = false
					reply.Error = err.Error()
				} else {
					reply.OK = true
					reply.Payload = res
				}
				client.sendMsg(reply)
			}(msg)
		}
	}
}

const maxAPIBodyBytes = 1 << 20 // 1 MB

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

// HandleAPIState returns JSON state snapshot over HTTP GET.
func (h *Hub) HandleAPIState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, h.Snapshot())
}

// HandleAPIAction triggers a plugin action over HTTP POST.
func (h *Hub) HandleAPIAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIBodyBytes)
	var req struct {
		Plugin  string          `json:"plugin"`
		Action  string          `json:"action"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Plugin == "" || req.Action == "" {
		writeJSONError(w, http.StatusBadRequest, "plugin and action required")
		return
	}
	res, err := h.InvokeAction(r.Context(), req.Plugin, req.Action, req.Payload)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "payload": res})
}

// HandleAPINotify pushes (POST) or dismisses (DELETE) a notification popup on all connected displays.
func (h *Hub) HandleAPINotify(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, maxAPIBodyBytes)
		var n protocol.Notification
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid json")
			return
		}
		if n.Title == "" && n.Body == "" {
			writeJSONError(w, http.StatusBadRequest, "title or body required")
			return
		}
		id := h.BroadcastNotify(n)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})

	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if id == "" && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxAPIBodyBytes)
			var req protocol.NotifyDismiss
			if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
				id = req.ID
			}
		}
		if id == "" {
			writeJSONError(w, http.StatusBadRequest, "id required")
			return
		}
		h.BroadcastNotifyDismiss(id)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})

	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

type serverPluginCtx struct {
	hub      *Hub
	pluginID string
}

func (c *serverPluginCtx) PublishState(state any) {
	c.hub.SetState(c.pluginID, state)
}

func (c *serverPluginCtx) PushNotify(n protocol.Notification) {
	if n.Plugin == "" {
		n.Plugin = c.pluginID
	}
	c.hub.BroadcastNotify(n)
}

func (c *serverPluginCtx) DismissNotify(id string) {
	c.hub.BroadcastNotifyDismiss(id)
}

func (c *serverPluginCtx) HasDisplays() bool {
	return c.hub.HasDisplays()
}

func (c *serverPluginCtx) WaitDisplays(ctx context.Context) bool {
	return c.hub.WaitDisplays(ctx)
}

func (c *serverPluginCtx) GetState(pluginID string) (json.RawMessage, bool) {
	return c.hub.GetState(pluginID)
}

func (c *serverPluginCtx) InvokePC(ctx context.Context, pluginID, action string, payload json.RawMessage) (json.RawMessage, error) {
	return c.hub.InvokePC(ctx, pluginID, action, payload)
}

func (c *serverPluginCtx) Logf(format string, args ...any) {
	log.Printf("[server:%s] "+format, append([]any{c.pluginID}, args...)...)
}
