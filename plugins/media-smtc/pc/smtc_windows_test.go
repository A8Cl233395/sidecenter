//go:build windows

package pc

import (
	"context"
	"testing"
	"time"
)

func TestHStringRoundTrip(t *testing.T) {
	cases := []string{
		"",
		"Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager",
		"网易云音乐 · ULTRA C",
	}
	for _, want := range cases {
		hs, err := newHString(want)
		if err != nil {
			t.Fatalf("newHString(%q) failed: %v", want, err)
		}
		got := hstringToGo(hs)
		deleteHString(hs)
		if got != want {
			t.Fatalf("hstring round-trip mismatch: want %q, got %q", want, got)
		}
	}
}

func TestSMTCClientPollAndClose(t *testing.T) {
	cli := newSMTCClient()
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st1, err := cli.Poll(ctx)
	if err != nil {
		t.Fatalf("first Poll failed: %v", err)
	}
	if st1.Status == "" {
		t.Fatalf("expected non-empty status, got %+v", st1)
	}

	// Second poll reuses cached manager and thumbnail.
	st2, err := cli.Poll(ctx)
	if err != nil {
		t.Fatalf("second Poll failed: %v", err)
	}
	if st2.Status == "" {
		t.Fatalf("expected non-empty status on second poll, got %+v", st2)
	}

	// Repeated Close must be safe.
	cli.Close()
	cli.Close()
}
