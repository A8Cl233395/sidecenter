package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"sidecenter/pkg/protocol"
)

// ServerContext is provided by the Hub server to each Server plugin.
type ServerContext interface {
	// PublishState updates this plugin's stored state on the Hub and broadcasts it to displays.
	PublishState(state any)
	// PushNotify broadcasts an interactive popup notification to all connected Web Displays.
	PushNotify(n protocol.Notification)
	// DismissNotify broadcasts a notification dismissal to all connected Web Displays.
	DismissNotify(id string)
	// HasDisplays reports whether at least one Web Display is currently connected to the Hub.
	HasDisplays() bool
	// WaitDisplays blocks until at least one Web Display is connected (returning true)
	// or ctx is cancelled (returning false).
	WaitDisplays(ctx context.Context) bool
	// GetState reads the current cached state for any plugin.
	GetState(pluginID string) (json.RawMessage, bool)
	// InvokePC sends an action directly to the connected PC Agent.
	InvokePC(ctx context.Context, pluginID, action string, payload json.RawMessage) (json.RawMessage, error)
	// Logf writes a prefixed log line for this plugin.
	Logf(format string, args ...any)
}

// ServerPlugin is implemented by plugins that have server-side logic or state enrichment.
type ServerPlugin interface {
	ID() string
	Start(ctx context.Context, srv ServerContext) error
	// OnPCState is called whenever the PC Agent publishes state for this plugin.
	// Return (newState, true) to replace/enrich the stored state, or (nil, false) to store raw as-is.
	OnPCState(ctx context.Context, raw json.RawMessage) (any, bool)
	// HandleAction optionally handles an action on the server before forwarding to PC.
	// Return handled=true if the server handled it; otherwise Hub forwards to PC Agent.
	HandleAction(ctx context.Context, action string, payload json.RawMessage) (handled bool, result any, err error)
}

var (
	srvMu      sync.RWMutex
	srvPlugins = make(map[string]ServerPlugin)
	srvOrder   []string
)

// RegisterServer registers a Server plugin at init() time (wired by plugingen).
func RegisterServer(p ServerPlugin) {
	srvMu.Lock()
	defer srvMu.Unlock()
	id := p.ID()
	if _, exists := srvPlugins[id]; exists {
		panic(fmt.Sprintf("duplicate Server plugin registered: %s", id))
	}
	srvPlugins[id] = p
	srvOrder = append(srvOrder, id)
}

// AllServer returns all registered Server plugins in registration order.
func AllServer() []ServerPlugin {
	srvMu.RLock()
	defer srvMu.RUnlock()
	out := make([]ServerPlugin, 0, len(srvOrder))
	for _, id := range srvOrder {
		out = append(out, srvPlugins[id])
	}
	return out
}

// GetServer looks up a Server plugin by ID.
func GetServer(id string) (ServerPlugin, bool) {
	srvMu.RLock()
	defer srvMu.RUnlock()
	p, ok := srvPlugins[id]
	return p, ok
}
