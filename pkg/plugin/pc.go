package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"sidecenter/pkg/protocol"
)

// PCContext is provided by the PC Agent runtime to each PC plugin.
type PCContext interface {
	// PublishState sends the latest plugin state to the Hub server.
	PublishState(state any)
	// PushNotify sends an interactive popup notification to all connected Web Displays.
	PushNotify(n protocol.Notification)
	// DismissNotify asks all connected Web Displays to close a notification by ID.
	DismissNotify(id string)
	// HasDisplays reports whether at least one Web Display is currently connected to the Hub.
	HasDisplays() bool
	// WaitDisplays blocks until at least one Web Display is connected (returning true)
	// or ctx is cancelled (returning false). Polling plugins should use this to sleep when idle.
	WaitDisplays(ctx context.Context) bool
	// Logf writes a prefixed log line for this plugin.
	Logf(format string, args ...any)
}

// PCPlugin is implemented by plugins that run on the user's PC.
type PCPlugin interface {
	ID() string
	Start(ctx context.Context, pc PCContext) error
	HandleAction(ctx context.Context, action string, payload json.RawMessage) (any, error)
}

var (
	pcMu      sync.RWMutex
	pcPlugins = make(map[string]PCPlugin)
	pcOrder   []string
)

// RegisterPC registers a PC plugin at init() time (wired by plugingen).
func RegisterPC(p PCPlugin) {
	pcMu.Lock()
	defer pcMu.Unlock()
	id := p.ID()
	if _, exists := pcPlugins[id]; exists {
		panic(fmt.Sprintf("duplicate PC plugin registered: %s", id))
	}
	pcPlugins[id] = p
	pcOrder = append(pcOrder, id)
}

// AllPC returns all registered PC plugins in registration order.
func AllPC() []PCPlugin {
	pcMu.RLock()
	defer pcMu.RUnlock()
	out := make([]PCPlugin, 0, len(pcOrder))
	for _, id := range pcOrder {
		out = append(out, pcPlugins[id])
	}
	return out
}

// GetPC looks up a PC plugin by ID.
func GetPC(id string) (PCPlugin, bool) {
	pcMu.RLock()
	defer pcMu.RUnlock()
	p, ok := pcPlugins[id]
	return p, ok
}
