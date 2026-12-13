package pc

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
)

const (
	pollInterval  = 10 * time.Minute
	fetchTimeout  = 5 * time.Second
	refreshMinGap = 2 * time.Second
)

// UsageBucket represents one quota window (e.g. weekly or 5h) inside a model group.
type UsageBucket struct {
	ID        string  `json:"id"`
	Label     string  `json:"label"`
	Window    string  `json:"window,omitempty"`  // "weekly" | "5h" | ...
	Remaining float64 `json:"remaining"`         // 0..100 percentage
	ResetAt   string  `json:"resetAt,omitempty"` // RFC3339 timestamp (empty when unused)
	Unused    bool    `json:"unused,omitempty"`  // true when resetAt is epoch/initial
}

// UsageGroup represents a model family group (e.g. "Gemini Models", "Claude and GPT models").
type UsageGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []UsageBucket `json:"buckets"`
}

// ProviderUsage is the normalized quota snapshot for one AI tool.
type ProviderUsage struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Status    string       `json:"status"` // "ok" | "offline" | "error"
	Detail    string       `json:"detail,omitempty"`
	Groups    []UsageGroup `json:"groups"`
	UpdatedAt int64        `json:"updatedAt,omitempty"`
}

// UsageState is published to Hub & Web Displays.
type UsageState struct {
	Providers []ProviderUsage `json:"providers"`
	UpdatedAt int64           `json:"updatedAt"`
}

type usageProvider interface {
	ID() string
	Fetch(ctx context.Context, logf func(string, ...any)) ProviderUsage
}

type usagePlugin struct {
	mu          sync.Mutex
	pctx        plugin.PCContext
	providers   []usageProvider
	lastPubHash string
	lastRefresh time.Time
	refreshCh   chan struct{}
}

func init() {
	plugin.RegisterPC(&usagePlugin{
		providers: []usageProvider{
			newAntigravityProvider(),
		},
		refreshCh: make(chan struct{}, 1),
	})
}

func (u *usagePlugin) ID() string { return "usage" }

func (u *usagePlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	u.mu.Lock()
	u.pctx = pctx
	u.mu.Unlock()

	go u.runLoop(ctx, pctx)
	return nil
}

func (u *usagePlugin) runLoop(ctx context.Context, pctx plugin.PCContext) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		if !pctx.WaitDisplays(ctx) {
			return
		}

		u.collectAndPublish(ctx, false)

		for pctx.HasDisplays() {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !pctx.HasDisplays() {
					break
				}
				u.collectAndPublish(ctx, false)
			case <-u.refreshCh:
				if !pctx.HasDisplays() {
					break
				}
				u.collectAndPublish(ctx, true)
			}
		}
	}
}

func (u *usagePlugin) collectAndPublish(ctx context.Context, force bool) {
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	u.mu.Lock()
	pctx := u.pctx
	u.mu.Unlock()

	logf := func(format string, args ...any) {
		if pctx != nil {
			pctx.Logf(format, args...)
		}
	}

	results := make([]ProviderUsage, 0, len(u.providers))
	for _, p := range u.providers {
		res := p.Fetch(fetchCtx, logf)
		if res.Groups == nil {
			res.Groups = []UsageGroup{}
		}
		results = append(results, res)
	}

	now := time.Now().UnixMilli()
	snap := UsageState{
		Providers: results,
		UpdatedAt: now,
	}

	hash := computeStateHash(results)

	u.mu.Lock()
	changed := force || hash != u.lastPubHash
	if changed {
		u.lastPubHash = hash
	}
	u.mu.Unlock()

	if changed && pctx != nil {
		pctx.PublishState(snap)
	}
}

func computeStateHash(providers []ProviderUsage) string {
	stripped := make([]ProviderUsage, len(providers))
	for i, p := range providers {
		p.UpdatedAt = 0
		stripped[i] = p
	}
	b, err := json.Marshal(stripped)
	if err != nil {
		return ""
	}
	return string(b)
}

func (u *usagePlugin) HandleAction(_ context.Context, action string, _ json.RawMessage) (any, error) {
	switch action {
	case "refresh":
		u.mu.Lock()
		since := time.Since(u.lastRefresh)
		if since >= refreshMinGap {
			u.lastRefresh = time.Now()
			select {
			case u.refreshCh <- struct{}{}:
			default:
			}
		}
		u.mu.Unlock()
		return map[string]any{"ok": true}, nil
	default:
		return nil, fmt.Errorf("unknown usage action: %s", action)
	}
}
