package pc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestParseQuotaSummary(t *testing.T) {
	raw := []byte(`{
		"groups": [
			{
				"displayName": "Gemini Models",
				"buckets": [
					{
						"bucketId": "gemini-5h",
						"displayName": "Five Hour Limit Remaining",
						"window": "5h",
						"remainingFraction": 0.871,
						"resetTime": "2026-12-13T15:49:14Z"
					},
					{
						"bucketId": "gemini-weekly",
						"displayName": "Weekly Limit Remaining",
						"window": "weekly",
						"remainingFraction": 0.964,
						"resetTime": "2026-12-20T08:41:40Z"
					}
				]
			},
			{
				"displayName": "Claude and GPT models",
				"buckets": [
					{
						"bucketId": "3p-weekly",
						"displayName": "Weekly Limit Remaining",
						"window": "weekly",
						"remainingFraction": 1.0,
						"resetTime": "1970-01-01T00:00:00Z"
					},
					{
						"bucketId": "3p-5h",
						"displayName": "Five Hour Limit Remaining",
						"window": "5h",
						"remainingFraction": 1.0,
						"resetTime": "1970-01-01T00:00:00Z"
					}
				]
			}
		]
	}`)

	got, ok := parseQuotaSummary(raw, 1700000000000)
	if !ok {
		t.Fatal("expected parseQuotaSummary to succeed")
	}
	if len(got.Groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(got.Groups))
	}

	g0 := got.Groups[0]
	if g0.Name != "Gemini Models" || len(g0.Buckets) != 2 {
		t.Fatalf("unexpected first group: %+v", g0)
	}
	// Weekly must be sorted before 5h.
	if g0.Buckets[0].Window != "weekly" || g0.Buckets[0].Remaining != 96 || g0.Buckets[0].Unused {
		t.Fatalf("unexpected weekly bucket: %+v", g0.Buckets[0])
	}
	if g0.Buckets[1].Window != "5h" || g0.Buckets[1].Remaining != 87 || g0.Buckets[1].Unused {
		t.Fatalf("unexpected 5h bucket: %+v", g0.Buckets[1])
	}

	g1 := got.Groups[1]
	if !g1.Buckets[0].Unused || g1.Buckets[0].ResetAt != "" {
		t.Fatalf("expected epoch reset time to be marked unused: %+v", g1.Buckets[0])
	}
	if !g1.Buckets[1].Unused || g1.Buckets[1].ResetAt != "" {
		t.Fatalf("expected epoch reset time to be marked unused: %+v", g1.Buckets[1])
	}
}

func TestAntigravityQueryEndpointPrefersQuotaSummary(t *testing.T) {
	var hitPaths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPaths = append(hitPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == agQuotaSummaryPath {
			_, _ = w.Write([]byte(`{"groups":[{"displayName":"Gemini Models","buckets":[{"bucketId":"gemini-weekly","window":"weekly","remainingFraction":0.96,"resetTime":"2026-12-20T08:41:40Z"},{"bucketId":"gemini-5h","window":"5h","remainingFraction":0.88,"resetTime":"2026-12-13T15:49:14Z"}]}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	portNum, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	p := newAntigravityProvider()
	got, ok := p.queryEndpoint(context.Background(), "https", uint16(portNum), "secret-token", 123)
	if !ok {
		t.Fatal("expected queryEndpoint to succeed")
	}
	if len(hitPaths) != 1 || hitPaths[0] != agQuotaSummaryPath {
		t.Fatalf("expected single hit to %s, got %v", agQuotaSummaryPath, hitPaths)
	}
	if len(got.Groups) != 1 || len(got.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected groups: %+v", got.Groups)
	}
}

func TestDiscoverDaemonCandidates(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`{"pid":1234,"httpsPort":51234,"httpPort":51235,"csrfToken":"tok-daemon"}`)
	if err := os.WriteFile(filepath.Join(dir, "hub_51234.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	cands := discoverDaemonCandidates(dir)
	if len(cands) != 2 {
		t.Fatalf("expected 2 candidates (https + http), got %d: %+v", len(cands), cands)
	}
	if cands[0].Ports[0] != 51234 || cands[0].Schemes[0] != "https" || cands[0].CSRFToken != "tok-daemon" {
		t.Fatalf("unexpected first candidate: %+v", cands[0])
	}
	if cands[1].Ports[0] != 51235 || cands[1].Schemes[0] != "http" {
		t.Fatalf("unexpected second candidate: %+v", cands[1])
	}
}
