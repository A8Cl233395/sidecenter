package pc

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"sidecenter/pkg/plugin"
	"sidecenter/pkg/protocol"
)

// Agent runs all compiled PC plugins and maintains a persistent connection to the Hub.
type Agent struct {
	hubURL   string
	token    string
	insecure bool
	onStatus func(connected bool)

	mu            sync.RWMutex
	conn          *websocket.Conn
	writeMu       sync.Mutex
	latestStates  map[string]json.RawMessage
	displayActive bool
	displayCh     chan struct{}
}

func NewAgent(hubURL, token string, insecure bool) *Agent {
	return &Agent{
		hubURL:       hubURL,
		token:        token,
		insecure:     insecure,
		latestStates: make(map[string]json.RawMessage),
		displayCh:    make(chan struct{}),
	}
}

// SetStatusCallback registers a callback invoked whenever Hub connection state changes.
func (a *Agent) SetStatusCallback(fn func(connected bool)) {
	a.onStatus = fn
}

func (a *Agent) notifyStatus(connected bool) {
	if a.onStatus != nil {
		a.onStatus(connected)
	}
}

// Run starts all PC plugins and keeps the WebSocket connection to the Hub alive until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for _, p := range plugin.AllPC() {
		p := p
		pctx := &pcPluginCtx{agent: a, pluginID: p.ID()}
		log.Printf("[pc] starting plugin: %s", p.ID())
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := p.Start(ctx, pctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("[pc] plugin %s exited with error: %v", p.ID(), err)
			}
		}()
	}
	defer waitPlugins(&wg, 1500*time.Millisecond)

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := a.connectAndServe(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("[pc] disconnected from hub (%v), reconnecting in %s...", err, backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
		if backoff < 5*time.Second {
			backoff *= 2
			if backoff > 5*time.Second {
				backoff = 5 * time.Second
			}
		}
	}
}

func waitPlugins(wg *sync.WaitGroup, timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("[pc] timed out waiting for plugins to clean up after %s", timeout)
	}
}

func (a *Agent) connectAndServe(ctx context.Context) error {
	headers := http.Header{}
	if a.token != "" {
		headers.Set("Authorization", "Bearer "+a.token)
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: 8 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: a.insecure,
		},
	}
	conn, _, err := dialer.DialContext(ctx, a.hubURL, headers)
	if err != nil {
		return err
	}
	defer conn.Close()

	a.mu.Lock()
	a.conn = conn
	a.mu.Unlock()
	a.notifyStatus(true)

	defer func() {
		a.mu.Lock()
		if a.conn == conn {
			a.conn = nil
		}
		a.mu.Unlock()
		a.setDisplayActive(false)
		a.notifyStatus(false)
	}()

	log.Printf("[pc] connected to hub: %s", a.hubURL)

	// Replay cached states immediately so Hub & displays get fresh data after reconnect.
	a.replayStates()

	_ = conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(protocol.WSPongWait))
	})

	// Connection-layer WebSocket Ping heartbeat goroutine.
	pingDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(protocol.WSPingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := a.sendPing(); err != nil {
					return
				}
			case <-pingDone:
				return
			case <-ctx.Done():
				_ = conn.Close()
				return
			}
		}
	}()
	defer close(pingDone)

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var msg protocol.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case protocol.TypeActionRequest:
			go a.handleAction(ctx, msg)
		case protocol.TypeDisplayActive:
			var da protocol.DisplayActive
			if err := json.Unmarshal(msg.Payload, &da); err == nil {
				a.setDisplayActive(da.Active)
				log.Printf("[pc] display active = %v", da.Active)
			}
		}
	}
}

func (a *Agent) handleAction(ctx context.Context, msg protocol.Message) {
	reply := protocol.Message{
		Type:      protocol.TypeActionResult,
		RequestID: msg.RequestID,
		Plugin:    msg.Plugin,
		Action:    msg.Action,
		Timestamp: time.Now().UnixMilli(),
	}

	p, ok := plugin.GetPC(msg.Plugin)
	if !ok {
		reply.OK = false
		reply.Error = fmt.Sprintf("PC plugin %q not found", msg.Plugin)
		_ = a.send(reply)
		return
	}

	res, err := p.HandleAction(ctx, msg.Action, msg.Payload)
	if err != nil {
		reply.OK = false
		reply.Error = err.Error()
	} else {
		reply.OK = true
		reply.Payload = protocol.MustMarshal(res)
	}
	_ = a.send(reply)
}

func (a *Agent) publishState(pluginID string, state any) {
	raw := protocol.MustMarshal(state)
	a.mu.Lock()
	a.latestStates[pluginID] = raw
	a.mu.Unlock()

	_ = a.send(protocol.Message{
		Type:      protocol.TypeStateUpdate,
		Plugin:    pluginID,
		Payload:   raw,
		Timestamp: time.Now().UnixMilli(),
	})
}

func (a *Agent) publishNotify(pluginID string, n protocol.Notification) {
	if n.Plugin == "" {
		n.Plugin = pluginID
	}
	if n.Timestamp == 0 {
		n.Timestamp = time.Now().UnixMilli()
	}
	if n.ID == "" {
		n.ID = fmt.Sprintf("pc-%s-%d", pluginID, n.Timestamp)
	}
	_ = a.send(protocol.Message{
		Type:      protocol.TypeNotify,
		Plugin:    n.Plugin,
		Payload:   protocol.MustMarshal(n),
		Timestamp: n.Timestamp,
	})
}

func (a *Agent) dismissNotify(id string) {
	if id == "" {
		return
	}
	_ = a.send(protocol.Message{
		Type:      protocol.TypeNotifyDismiss,
		Payload:   protocol.MustMarshal(protocol.NotifyDismiss{ID: id}),
		Timestamp: time.Now().UnixMilli(),
	})
}

func (a *Agent) replayStates() {
	a.mu.RLock()
	copied := make(map[string]json.RawMessage, len(a.latestStates))
	for k, v := range a.latestStates {
		copied[k] = v
	}
	a.mu.RUnlock()

	for id, raw := range copied {
		_ = a.send(protocol.Message{
			Type:      protocol.TypeStateUpdate,
			Plugin:    id,
			Payload:   raw,
			Timestamp: time.Now().UnixMilli(),
		})
	}
}

func (a *Agent) send(msg protocol.Message) error {
	a.mu.RLock()
	conn := a.conn
	a.mu.RUnlock()
	if conn == nil {
		return errors.New("not connected")
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, b)
}

func (a *Agent) sendPing() error {
	a.mu.RLock()
	conn := a.conn
	a.mu.RUnlock()
	if conn == nil {
		return errors.New("not connected")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	return conn.WriteMessage(websocket.PingMessage, nil)
}

func (a *Agent) setDisplayActive(active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.displayActive == active {
		return
	}
	a.displayActive = active
	close(a.displayCh)
	a.displayCh = make(chan struct{})
}

func (a *Agent) hasDisplays() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.displayActive
}

func (a *Agent) waitDisplays(ctx context.Context) bool {
	for {
		a.mu.RLock()
		if a.displayActive {
			a.mu.RUnlock()
			return true
		}
		ch := a.displayCh
		a.mu.RUnlock()

		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}

type pcPluginCtx struct {
	agent    *Agent
	pluginID string
}

func (c *pcPluginCtx) PublishState(state any) {
	c.agent.publishState(c.pluginID, state)
}

func (c *pcPluginCtx) PushNotify(n protocol.Notification) {
	c.agent.publishNotify(c.pluginID, n)
}

func (c *pcPluginCtx) DismissNotify(id string) {
	c.agent.dismissNotify(id)
}

func (c *pcPluginCtx) HasDisplays() bool {
	return c.agent.hasDisplays()
}

func (c *pcPluginCtx) WaitDisplays(ctx context.Context) bool {
	return c.agent.waitDisplays(ctx)
}

func (c *pcPluginCtx) Logf(format string, args ...any) {
	log.Printf("[pc:%s] "+format, append([]any{c.pluginID}, args...)...)
}
