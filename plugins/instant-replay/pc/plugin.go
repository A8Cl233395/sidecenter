package pc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"sidecenter/pkg/plugin"
)

// ReplayState is published by the PC instant-replay plugin.
type ReplayState struct {
	Ready       bool   `json:"ready"`
	Mode        string `json:"mode"`   // "hotkey", "obs", or "mock"
	Target      string `json:"target"` // e.g. "Ctrl+Alt+Shift+S" or "ws://127.0.0.1:4455"
	SaveCount   int    `json:"saveCount"`
	LastMessage string `json:"lastMessage,omitempty"`
}

type replayPlugin struct {
	mu      sync.Mutex
	pcCtx   plugin.PCContext
	mode    string
	hotkey  string
	obsURL  string
	obsPass string
	state   ReplayState
}

func init() {
	mode := strings.ToLower(envOr("SIDECENTER_REPLAY_MODE", "hotkey"))
	hotkey := envOr("SIDECENTER_REPLAY_HOTKEY", "Ctrl+Alt+Shift+S")
	obsURL := envOr("SIDECENTER_OBS_URL", "ws://127.0.0.1:4455")
	obsPass := os.Getenv("SIDECENTER_OBS_PASSWORD")

	target := hotkey
	if mode == "obs" {
		target = obsURL
	} else if mode == "mock" {
		target = "dry-run"
	}

	plugin.RegisterPC(&replayPlugin{
		mode:    mode,
		hotkey:  hotkey,
		obsURL:  obsURL,
		obsPass: obsPass,
		state: ReplayState{
			Ready:       true,
			Mode:        mode,
			Target:      target,
			LastMessage: "Ready",
		},
	})
}

func (p *replayPlugin) ID() string { return "instant-replay" }

func (p *replayPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	p.mu.Lock()
	p.pcCtx = pctx
	st := p.state
	p.mu.Unlock()

	pctx.Logf("initialized in %s mode (%s)", st.Mode, st.Target)
	pctx.PublishState(st)
	<-ctx.Done()
	return ctx.Err()
}

func (p *replayPlugin) HandleAction(ctx context.Context, action string, _ json.RawMessage) (any, error) {
	if action != "save" {
		return nil, fmt.Errorf("unsupported instant-replay action: %s", action)
	}

	var err error
	switch p.mode {
	case "hotkey":
		err = sendHotkey(p.hotkey)
	case "obs":
		err = triggerOBSReplay(ctx, p.obsURL, p.obsPass)
	case "mock":
		err = nil
	default:
		err = fmt.Errorf("unknown replay mode: %s", p.mode)
	}

	p.mu.Lock()
	if err != nil {
		p.state.LastMessage = "Failed: " + err.Error()
		st := p.state
		p.mu.Unlock()
		if p.pcCtx != nil {
			p.pcCtx.PublishState(st)
		}
		return nil, err
	}

	p.state.SaveCount++
	p.state.LastMessage = fmt.Sprintf("Saved via %s (%s)", p.mode, p.state.Target)
	st := p.state
	p.mu.Unlock()

	if p.pcCtx != nil {
		p.pcCtx.PublishState(st)
	}
	return map[string]any{
		"count": st.SaveCount,
		"mode":  st.Mode,
	}, nil
}

// triggerOBSReplay connects to OBS WebSocket v5 and sends SaveReplayBuffer.
func triggerOBSReplay(ctx context.Context, obsURL, password string) error {
	dialer := websocket.Dialer{HandshakeTimeout: 4 * time.Second}
	conn, _, err := dialer.DialContext(ctx, obsURL, nil)
	if err != nil {
		return fmt.Errorf("connect OBS failed: %w", err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))

	// 1. Read Hello (op=0)
	var hello struct {
		Op int `json:"op"`
		D  struct {
			RPCVersion     int `json:"rpcVersion"`
			Authentication *struct {
				Challenge string `json:"challenge"`
				Salt      string `json:"salt"`
			} `json:"authentication"`
		} `json:"d"`
	}
	if err := conn.ReadJSON(&hello); err != nil {
		return fmt.Errorf("OBS hello read failed: %w", err)
	}

	// 2. Send Identify (op=1)
	identData := map[string]any{"rpcVersion": 1}
	if hello.D.Authentication != nil && password != "" {
		secretHash := sha256.Sum256([]byte(password + hello.D.Authentication.Salt))
		secretB64 := base64.StdEncoding.EncodeToString(secretHash[:])
		authHash := sha256.Sum256([]byte(secretB64 + hello.D.Authentication.Challenge))
		identData["authentication"] = base64.StdEncoding.EncodeToString(authHash[:])
	}
	if err := conn.WriteJSON(map[string]any{"op": 1, "d": identData}); err != nil {
		return fmt.Errorf("OBS identify write failed: %w", err)
	}

	// 3. Read Identified (op=2)
	var identified struct {
		Op int `json:"op"`
	}
	if err := conn.ReadJSON(&identified); err != nil || identified.Op != 2 {
		return fmt.Errorf("OBS identify failed (op=%d, err=%v)", identified.Op, err)
	}

	// 4. Send Request (op=6): SaveReplayBuffer
	if err := conn.WriteJSON(map[string]any{
		"op": 6,
		"d": map[string]any{
			"requestType": "SaveReplayBuffer",
			"requestId":   "sidecenter-save",
		},
	}); err != nil {
		return fmt.Errorf("OBS request write failed: %w", err)
	}

	// 5. Read RequestResponse (op=7)
	for i := 0; i < 5; i++ {
		var resp struct {
			Op int `json:"op"`
			D  struct {
				RequestStatus struct {
					Result  bool   `json:"result"`
					Comment string `json:"comment"`
				} `json:"requestStatus"`
			} `json:"d"`
		}
		if err := conn.ReadJSON(&resp); err != nil {
			return fmt.Errorf("OBS response read failed: %w", err)
		}
		if resp.Op == 7 {
			if !resp.D.RequestStatus.Result {
				return fmt.Errorf("OBS rejected SaveReplayBuffer: %s", resp.D.RequestStatus.Comment)
			}
			return nil
		}
	}
	return fmt.Errorf("OBS did not return SaveReplayBuffer response")
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
