package server

import (
	"context"
	"encoding/json"
	"sync"

	"sidecenter/pkg/plugin"
)

const maxCachedProviders = 32

// UsageBucket mirrors the PC-published bucket structure.
type UsageBucket struct {
	ID        string  `json:"id"`
	Label     string  `json:"label"`
	Window    string  `json:"window,omitempty"`
	Remaining float64 `json:"remaining"`
	ResetAt   string  `json:"resetAt,omitempty"`
	Unused    bool    `json:"unused,omitempty"`
}

// UsageGroup mirrors the PC-published model group structure.
type UsageGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []UsageBucket `json:"buckets"`
}

// ProviderUsage is enriched by the Hub Server with in-memory fallback caching.
type ProviderUsage struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Status    string       `json:"status"` // "ok" | "offline" | "error"
	Cached    bool         `json:"cached,omitempty"`
	Detail    string       `json:"detail,omitempty"`
	Groups    []UsageGroup `json:"groups"`
	UpdatedAt int64        `json:"updatedAt,omitempty"`
}

// UsageState is stored on the Hub Server and broadcast to Web Displays.
type UsageState struct {
	Providers []ProviderUsage `json:"providers"`
	UpdatedAt int64           `json:"updatedAt"`
}

type usageServerPlugin struct {
	mu    sync.Mutex
	cache map[string]ProviderUsage
	order []string
}

func init() {
	plugin.RegisterServer(newUsageServerPlugin())
}

func newUsageServerPlugin() *usageServerPlugin {
	return &usageServerPlugin{
		cache: make(map[string]ProviderUsage),
	}
}

func (p *usageServerPlugin) ID() string { return "usage" }

func (p *usageServerPlugin) Start(ctx context.Context, _ plugin.ServerContext) error {
	<-ctx.Done()
	return ctx.Err()
}

func (p *usageServerPlugin) OnPCState(_ context.Context, raw json.RawMessage) (any, bool) {
	var st UsageState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	for i := range st.Providers {
		prov := &st.Providers[i]
		if prov.ID == "" {
			continue
		}
		if prov.Status == "ok" && len(prov.Groups) > 0 {
			prov.Cached = false
			p.putCacheLocked(cloneProvider(*prov))
			continue
		}
		if cached, ok := p.cache[prov.ID]; ok {
			merged := cloneProvider(cached)
			merged.Status = "ok"
			merged.Cached = true
			merged.Detail = prov.Detail
			if prov.Name != "" {
				merged.Name = prov.Name
			}
			st.Providers[i] = merged
		}
	}

	return st, true
}

func (p *usageServerPlugin) HandleAction(_ context.Context, _ string, _ json.RawMessage) (bool, any, error) {
	return false, nil, nil
}

func (p *usageServerPlugin) putCacheLocked(prov ProviderUsage) {
	if _, exists := p.cache[prov.ID]; !exists {
		if len(p.order) >= maxCachedProviders {
			evictID := p.order[0]
			p.order = p.order[1:]
			delete(p.cache, evictID)
		}
		p.order = append(p.order, prov.ID)
	}
	p.cache[prov.ID] = prov
}

func cloneProvider(src ProviderUsage) ProviderUsage {
	dst := src
	if len(src.Groups) > 0 {
		dst.Groups = make([]UsageGroup, len(src.Groups))
		for i, g := range src.Groups {
			gc := g
			if len(g.Buckets) > 0 {
				gc.Buckets = make([]UsageBucket, len(g.Buckets))
				copy(gc.Buckets, g.Buckets)
			}
			dst.Groups[i] = gc
		}
	}
	return dst
}
