package pc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveAvatarPrefersSiblingWebP(t *testing.T) {
	dir := t.TempDir()
	webpPath := filepath.Join(dir, "abc.webp")
	pngPath := filepath.Join(dir, "abc.webp.png")

	// Minimal valid WebP RIFF header + PNG header
	webpBytes := []byte("RIFF\x10\x00\x00\x00WEBPVP8 \x00\x00\x00\x00")
	pngBytes := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 100))

	if err := os.WriteFile(webpPath, webpBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	p := &oopzPlugin{
		avatarDataCache: make(map[string]cachedAvatarData),
	}

	got := p.resolveAvatar(pngPath)
	if !strings.HasPrefix(got, "data:image/webp;base64,") {
		t.Fatalf("expected webp data URI, got: %q", got)
	}

	// Missing local path should return empty string, not leak filesystem path.
	if missing := p.resolveAvatar(filepath.Join(dir, "does_not_exist.png")); missing != "" {
		t.Fatalf("expected empty string for missing local path, got: %q", missing)
	}

	// HTTPS URL should pass through unchanged.
	url := "https://usercdn.oopz.cn/person/avatar/test.webp"
	if gotURL := p.resolveAvatar(url); gotURL != url {
		t.Fatalf("expected URL pass-through, got: %q", gotURL)
	}
}

func TestHandleOverlayWSMessage(t *testing.T) {
	p := &oopzPlugin{
		connected:       true,
		selfUID:         "self1234567890123456789012345678",
		memberSet:       make(map[string]struct{}),
		userCache:       map[string]cachedUser{"self1234567890123456789012345678": {Name: "MeUser"}},
		avatarDataCache: make(map[string]cachedAvatarData),
		areaNicknames:   make(map[string]map[string]string),
	}

	msg, _ := json.Marshal(map[string]any{
		"cmd":     "members",
		"visible": true,
		"members": []map[string]any{
			{"name": "FriendA", "avatar": "https://example.com/a.webp", "talking": true, "muted": false},
			{"name": "MeUser", "avatar": "https://example.com/me.webp", "talking": false, "muted": true},
		},
	})
	p.handleOverlayWSMessage(msg)

	if !p.inChannel {
		t.Fatalf("expected inChannel=true after overlay members")
	}
	if len(p.overlayMembers) != 2 {
		t.Fatalf("expected 2 overlayMembers, got %d", len(p.overlayMembers))
	}
	if !p.overlayMembers[0].Talking || p.overlayMembers[0].Muted {
		t.Fatalf("unexpected first overlay member state: %+v", p.overlayMembers[0])
	}
	if !p.overlayMembers[1].Muted {
		t.Fatalf("expected second overlay member muted=true")
	}
}
