package server

import (
	"context"
	"encoding/json"
	"testing"
)

func TestUsageServerMemoryCacheFallback(t *testing.T) {
	p := newUsageServerPlugin()
	ctx := context.Background()

	// 1. Live fetch succeeds -> populates server memory cache, cached=false.
	livePayload := mustMarshal(t, UsageState{
		UpdatedAt: 1000,
		Providers: []ProviderUsage{
			{
				ID:        "antigravity",
				Name:      "Antigravity",
				Status:    "ok",
				UpdatedAt: 1000,
				Groups: []UsageGroup{
					{
						Name: "Gemini Models",
						Buckets: []UsageBucket{
							{ID: "gemini-weekly", Window: "weekly", Remaining: 95, ResetAt: "2026-12-20T08:41:40Z"},
							{ID: "gemini-5h", Window: "5h", Remaining: 84, ResetAt: "2026-12-13T15:49:14Z"},
						},
					},
				},
			},
		},
	})

	out1, replaced := p.OnPCState(ctx, livePayload)
	if !replaced {
		t.Fatal("expected OnPCState to return replaced=true")
	}
	st1 := out1.(UsageState)
	if st1.Providers[0].Cached || st1.Providers[0].Status != "ok" {
		t.Fatalf("expected live ok provider, got %+v", st1.Providers[0])
	}

	// 2. Subsequent offline/error for antigravity -> serves cached groups with cached=true,
	//    while an uncached offline provider remains offline.
	offlinePayload := mustMarshal(t, UsageState{
		UpdatedAt: 2000,
		Providers: []ProviderUsage{
			{ID: "antigravity", Name: "Antigravity", Status: "offline", Detail: "Antigravity not running"},
			{ID: "other", Name: "Other AI", Status: "offline", Detail: "Not running"},
		},
	})

	out2, _ := p.OnPCState(ctx, offlinePayload)
	st2 := out2.(UsageState)
	ag := st2.Providers[0]
	if ag.Status != "ok" || !ag.Cached || len(ag.Groups) != 1 || ag.Groups[0].Buckets[1].Remaining != 84 || ag.UpdatedAt != 1000 {
		t.Fatalf("expected cached fallback for antigravity, got %+v", ag)
	}
	other := st2.Providers[1]
	if other.Status != "offline" || other.Cached {
		t.Fatalf("expected uncached provider to stay offline, got %+v", other)
	}

	// 3. Live fetch recovers -> updates cache and clears cached flag.
	recoveredPayload := mustMarshal(t, UsageState{
		UpdatedAt: 3000,
		Providers: []ProviderUsage{
			{
				ID:        "antigravity",
				Name:      "Antigravity",
				Status:    "ok",
				UpdatedAt: 3000,
				Groups: []UsageGroup{
					{
						Name: "Gemini Models",
						Buckets: []UsageBucket{
							{ID: "gemini-weekly", Window: "weekly", Remaining: 90, ResetAt: "2026-12-20T08:41:40Z"},
						},
					},
				},
			},
		},
	})

	out3, _ := p.OnPCState(ctx, recoveredPayload)
	st3 := out3.(UsageState)
	if st3.Providers[0].Cached || st3.Providers[0].Groups[0].Buckets[0].Remaining != 90 {
		t.Fatalf("expected recovered live data, got %+v", st3.Providers[0])
	}
}

func mustMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
