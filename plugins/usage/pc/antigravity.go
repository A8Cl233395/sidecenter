package pc

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	agQuotaSummaryPath = "/exa.language_server_pb.LanguageServerService/RetrieveUserQuotaSummary"
	agRequestTimeout   = 2500 * time.Millisecond
	agMaxResponseBytes = 512 * 1024
)

type agCandidate struct {
	PID       uint32
	CSRFToken string
	Ports     []uint16
	Schemes   []string
}

type agCachedEndpoint struct {
	PID       uint32
	Port      uint16
	Scheme    string
	CSRFToken string
}

type antigravityProvider struct {
	mu      sync.Mutex
	cached  *agCachedEndpoint
	httpCli *http.Client
}

func newAntigravityProvider() *antigravityProvider {
	return &antigravityProvider{
		httpCli: &http.Client{
			Timeout: agRequestTimeout,
			Transport: &http.Transport{
				// Local language server uses a self-signed cert on 127.0.0.1 only.
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				MaxIdleConns:    2,
				IdleConnTimeout: 90 * time.Second,
			},
		},
	}
}

func (a *antigravityProvider) ID() string { return "antigravity" }

func (a *antigravityProvider) Fetch(ctx context.Context, logf func(string, ...any)) ProviderUsage {
	now := time.Now().UnixMilli()
	base := ProviderUsage{
		ID:        "antigravity",
		Name:      "Antigravity",
		Groups:    []UsageGroup{},
		UpdatedAt: now,
	}

	// 1. Fast path: reuse cached loopback endpoint.
	a.mu.Lock()
	ep := a.cached
	a.mu.Unlock()

	if ep != nil {
		if parsed, ok := a.queryEndpoint(ctx, ep.Scheme, ep.Port, ep.CSRFToken, now); ok {
			return parsed
		}
		a.mu.Lock()
		if a.cached == ep {
			a.cached = nil
		}
		a.mu.Unlock()
	}

	// 2. Discovery path: Antigravity daemon descriptor files (~/.gemini/antigravity/daemon/*.json).
	candidates := discoverDaemonCandidates(defaultDaemonDir())
	if len(candidates) == 0 {
		base.Status = "offline"
		base.Detail = "Antigravity not running"
		return base
	}

	for _, cand := range candidates {
		schemes := cand.Schemes
		if len(schemes) == 0 {
			schemes = []string{"https", "http"}
		}
		for _, port := range cand.Ports {
			for _, scheme := range schemes {
				parsed, ok := a.queryEndpoint(ctx, scheme, port, cand.CSRFToken, now)
				if !ok {
					continue
				}
				a.mu.Lock()
				a.cached = &agCachedEndpoint{
					PID:       cand.PID,
					Port:      port,
					Scheme:    scheme,
					CSRFToken: cand.CSRFToken,
				}
				a.mu.Unlock()
				if logf != nil {
					logf("antigravity connected: pid=%d %s://127.0.0.1:%d groups=%d", cand.PID, scheme, port, len(parsed.Groups))
				}
				return parsed
			}
		}
	}

	base.Status = "offline"
	base.Detail = "Local language server unreachable"
	return base
}

func (a *antigravityProvider) queryEndpoint(
	ctx context.Context,
	scheme string,
	port uint16,
	csrfToken string,
	now int64,
) (ProviderUsage, bool) {
	raw, err := a.callRPC(ctx, scheme, port, agQuotaSummaryPath, csrfToken, []byte(`{}`))
	if err != nil {
		return ProviderUsage{}, false
	}
	return parseQuotaSummary(raw, now)
}

func (a *antigravityProvider) callRPC(
	ctx context.Context,
	scheme string,
	port uint16,
	path string,
	csrfToken string,
	body []byte,
) ([]byte, error) {
	url := fmt.Sprintf("%s://127.0.0.1:%d%s", scheme, port, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	if csrfToken != "" {
		req.Header.Set("X-Codeium-Csrf-Token", csrfToken)
	}

	resp, err := a.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, agMaxResponseBytes))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errors.New("empty response")
	}
	return raw, nil
}

// --- Daemon descriptor discovery (~/.gemini/antigravity/daemon/*.json) ---

type agDaemonDescriptor struct {
	PID       uint32 `json:"pid"`
	HTTPSPort uint16 `json:"httpsPort"`
	HTTPPort  uint16 `json:"httpPort"`
	CSRFToken string `json:"csrfToken"`
}

func defaultDaemonDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity", "daemon")
}

func discoverDaemonCandidates(dir string) []agCandidate {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	type fileEntry struct {
		path    string
		modTime time.Time
	}
	var files []fileEntry
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		info, statErr := e.Info()
		if statErr != nil {
			continue
		}
		files = append(files, fileEntry{
			path:    filepath.Join(dir, e.Name()),
			modTime: info.ModTime(),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	if len(files) > 10 {
		files = files[:10]
	}

	var out []agCandidate
	for _, f := range files {
		raw, readErr := os.ReadFile(f.path)
		if readErr != nil || len(raw) == 0 || len(raw) > 64*1024 {
			continue
		}
		var desc agDaemonDescriptor
		if json.Unmarshal(raw, &desc) != nil {
			continue
		}
		csrf := strings.TrimSpace(desc.CSRFToken)
		if csrf == "" {
			continue
		}
		if desc.HTTPSPort > 0 {
			out = append(out, agCandidate{
				PID:       desc.PID,
				CSRFToken: csrf,
				Ports:     []uint16{desc.HTTPSPort},
				Schemes:   []string{"https"},
			})
		}
		if desc.HTTPPort > 0 {
			out = append(out, agCandidate{
				PID:       desc.PID,
				CSRFToken: csrf,
				Ports:     []uint16{desc.HTTPPort},
				Schemes:   []string{"http"},
			})
		}
	}
	return out
}

// --- RetrieveUserQuotaSummary parser ---

func parseQuotaSummary(raw []byte, now int64) (ProviderUsage, bool) {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return ProviderUsage{}, false
	}

	rawGroups := findGroupArray(root, 0)
	if len(rawGroups) == 0 {
		return ProviderUsage{}, false
	}

	groups := make([]UsageGroup, 0, len(rawGroups))
	for _, item := range rawGroups {
		gm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		gName := firstStringField(gm, "displayName", "name")
		rawBuckets := firstArrayField(gm, "buckets", "quotaBuckets")
		if gName == "" || len(rawBuckets) == 0 {
			continue
		}

		buckets := make([]UsageBucket, 0, len(rawBuckets))
		for i, bi := range rawBuckets {
			bm, ok := bi.(map[string]any)
			if !ok {
				continue
			}
			if disabled, ok := bm["disabled"].(bool); ok && disabled {
				continue
			}
			id := firstStringField(bm, "bucketId", "id")
			if id == "" {
				id = fmt.Sprintf("%s-%d", slugify(gName), i)
			}
			label := firstStringField(bm, "displayName", "name")
			win := detectWindow(firstStringField(bm, "window"), id, label)
			if label == "" {
				if win == "weekly" {
					label = "Weekly Limit Remaining"
				} else if win == "5h" {
					label = "Five Hour Limit Remaining"
				}
			}

			rem := 0.0
			if frac, ok := firstFloatField(bm, "remainingFraction", "remaining_fraction"); ok {
				rem = clampPct(frac * 100)
			}
			resetAt, unused := normalizeResetTime(firstStringField(bm, "resetTime", "reset_time"))

			buckets = append(buckets, UsageBucket{
				ID:        id,
				Label:     label,
				Window:    win,
				Remaining: rem,
				ResetAt:   resetAt,
				Unused:    unused,
			})
		}
		if len(buckets) == 0 {
			continue
		}

		sort.SliceStable(buckets, func(i, j int) bool {
			return windowSortRank(buckets[i].Window) < windowSortRank(buckets[j].Window)
		})

		groups = append(groups, UsageGroup{
			Name:        gName,
			Description: firstStringField(gm, "description"),
			Buckets:     buckets,
		})
	}

	if len(groups) == 0 {
		return ProviderUsage{}, false
	}

	return ProviderUsage{
		ID:        "antigravity",
		Name:      "Antigravity",
		Status:    "ok",
		Groups:    groups,
		UpdatedAt: now,
	}, true
}

func findGroupArray(node any, depth int) []any {
	if depth > 4 {
		return nil
	}
	switch v := node.(type) {
	case []any:
		for _, el := range v {
			if m, ok := el.(map[string]any); ok {
				if len(firstArrayField(m, "buckets", "quotaBuckets")) > 0 {
					return v
				}
			}
		}
	case map[string]any:
		for _, child := range v {
			if found := findGroupArray(child, depth+1); len(found) > 0 {
				return found
			}
		}
	}
	return nil
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func firstArrayField(m map[string]any, keys ...string) []any {
	for _, k := range keys {
		if v, ok := m[k].([]any); ok && len(v) > 0 {
			return v
		}
	}
	return nil
}

func firstFloatField(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k].(float64); ok {
			return v, true
		}
	}
	return 0, false
}

func detectWindow(window, id, label string) string {
	for _, s := range []string{window, id, label} {
		lower := strings.ToLower(strings.TrimSpace(s))
		if strings.Contains(lower, "week") {
			return "weekly"
		}
		if strings.Contains(lower, "5h") || strings.Contains(lower, "five hour") || strings.Contains(lower, "5-hour") {
			return "5h"
		}
	}
	return strings.ToLower(strings.TrimSpace(window))
}

func windowSortRank(window string) int {
	switch window {
	case "weekly":
		return 0
	case "5h":
		return 1
	default:
		return 2
	}
}

func normalizeResetTime(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", true
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s, false
	}
	if t.Unix() <= 0 {
		return "", true
	}
	return s, false
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v)
}

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "bucket"
	}
	return res
}
