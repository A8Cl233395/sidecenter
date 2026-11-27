package pc

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
	"sidecenter/pkg/protocol"
)

type winToastRow struct {
	ID          int64
	ArrivalTime int64
	PrimaryID   string
	Payload     []byte
}

type toastActionSpec struct {
	Content        string
	Arguments      string
	ActivationType string
}

type parsedToast struct {
	Title          string
	Body           string
	Launch         string
	ActivationType string
	Actions        []toastActionSpec
}

type activateReq struct {
	ID             int64  `json:"id"`
	PrimaryID      string `json:"primaryId"`
	Title          string `json:"title"`
	Launch         string `json:"launch,omitempty"`
	ActivationType string `json:"activationType,omitempty"`
	ButtonLabel    string `json:"buttonLabel,omitempty"`
	Arguments      string `json:"arguments,omitempty"`
}

const (
	quietProfileUnrestricted = "Microsoft.QuietHoursProfile.Unrestricted"
	quietProfileAlarmsOnly   = "Microsoft.QuietHoursProfile.AlarmsOnly"
)

type winNotifyState struct {
	SuppressEnabled bool   `json:"suppressEnabled"`
	Suppressed      bool   `json:"suppressed"`
	RequirePresence bool   `json:"requirePresence,omitempty"`
	LastError       string `json:"lastError,omitempty"`
}

type winNotifyPlugin struct {
	mu     sync.Mutex
	pctx   plugin.PCContext
	seen   map[int64]struct{}
	pushed map[int64]struct{}

	suppressMu         sync.Mutex
	suppressEnabled    bool
	requirePresence    bool
	presenceLeaseUntil time.Time
	suppressedByUs     bool
	savedProfile       string
	lastPublished      winNotifyState
	hasPublished       bool
}

func init() {
	plugin.RegisterPC(&winNotifyPlugin{
		seen:   make(map[int64]struct{}),
		pushed: make(map[int64]struct{}),
	})
}

func (p *winNotifyPlugin) ID() string { return "win-notify" }

func (p *winNotifyPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	p.pctx = pctx
	if runtime.GOOS != "windows" {
		<-ctx.Done()
		return ctx.Err()
	}
	defer p.restoreQuietHours(pctx)

	for {
		// Ensure PC toast suppression is released whenever no display is connected.
		p.reconcileSuppress(pctx)

		// Sleep with zero CPU/IO while no Web Display is connected.
		if !pctx.WaitDisplays(ctx) {
			return ctx.Err()
		}

		// Re-apply suppression if enabled now that a display is active.
		p.reconcileSuppress(pctx)

		// Seed existing notification IDs on wake so old Action Center items don't flood the screen.
		lastSig := wpnDBSignature()
		if rows, err := queryWindowsToasts(); err == nil {
			seeded := make(map[int64]struct{}, len(rows))
			for _, r := range rows {
				seeded[r.ID] = struct{}{}
			}
			p.mu.Lock()
			p.seen = seeded
			p.mu.Unlock()
		} else {
			pctx.Logf("initial wpndatabase query failed: %v", err)
		}

		ticker := time.NewTicker(400 * time.Millisecond)
		for pctx.HasDisplays() {
			select {
			case <-ticker.C:
				if !pctx.HasDisplays() {
					break
				}
				p.checkPresenceLeaseExpiry(pctx)
				sig := wpnDBSignature()
				if sig == "" || sig == lastSig {
					continue
				}
				lastSig = sig
				p.syncToasts(pctx)
			case <-ctx.Done():
				ticker.Stop()
				return ctx.Err()
			}
		}
		ticker.Stop()
		p.reconcileSuppress(pctx)
	}
}

func (p *winNotifyPlugin) checkPresenceLeaseExpiry(pctx plugin.PCContext) {
	p.suppressMu.Lock()
	expired := p.suppressedByUs && p.requirePresence && !time.Now().Before(p.presenceLeaseUntil)
	p.suppressMu.Unlock()
	if expired {
		p.reconcileSuppress(pctx)
	}
}

// reconcileSuppress synchronizes Windows Focus Assist (Quiet Hours) with the desired suppression state.
// It only takes over when the user's current profile is Unrestricted, and always restores the saved profile
// when displays disconnect, suppression is disabled, or the presence lease expires.
func (p *winNotifyPlugin) reconcileSuppress(pctx plugin.PCContext) winNotifyState {
	p.suppressMu.Lock()
	defer p.suppressMu.Unlock()

	hasDisplays := pctx != nil && pctx.HasDisplays()
	presenceOK := !p.requirePresence || time.Now().Before(p.presenceLeaseUntil)
	wantSuppress := hasDisplays && p.suppressEnabled && presenceOK
	var lastErr string

	if wantSuppress && !p.suppressedByUs {
		cur, err := getQuietHoursProfile()
		if err != nil {
			lastErr = err.Error()
			if pctx != nil {
				pctx.Logf("quiet hours query failed: %v", err)
			}
		} else if cur == "" || strings.EqualFold(cur, quietProfileUnrestricted) {
			if err := setQuietHoursProfile(quietProfileAlarmsOnly); err != nil {
				lastErr = err.Error()
				if pctx != nil {
					pctx.Logf("quiet hours enable failed: %v", err)
				}
			} else {
				if cur == "" {
					cur = quietProfileUnrestricted
				}
				p.savedProfile = cur
				p.suppressedByUs = true
				if pctx != nil {
					pctx.Logf("PC toasts suppressed (Focus Assist -> AlarmsOnly, saved=%s)", p.savedProfile)
				}
			}
		} else if pctx != nil {
			// Respect the user's existing manual Focus Assist profile without overwriting it.
			pctx.Logf("skipping Focus Assist takeover; user profile already %s", cur)
		}
	} else if !wantSuppress && p.suppressedByUs {
		target := p.savedProfile
		if target == "" {
			target = quietProfileUnrestricted
		}
		if err := setQuietHoursProfile(target); err != nil {
			lastErr = err.Error()
			if pctx != nil {
				pctx.Logf("quiet hours restore(%s) failed: %v", target, err)
			}
		} else {
			p.suppressedByUs = false
			p.savedProfile = ""
			if pctx != nil {
				pctx.Logf("PC toasts restored (Focus Assist -> %s)", target)
			}
		}
	}

	st := winNotifyState{
		SuppressEnabled: p.suppressEnabled,
		Suppressed:      p.suppressedByUs,
		RequirePresence: p.requirePresence,
		LastError:       lastErr,
	}
	if pctx != nil && (!p.hasPublished || p.lastPublished != st) {
		p.lastPublished = st
		p.hasPublished = true
		pctx.PublishState(st)
	}
	return st
}

func (p *winNotifyPlugin) restoreQuietHours(pctx plugin.PCContext) {
	p.suppressMu.Lock()
	if !p.suppressedByUs {
		p.suppressMu.Unlock()
		return
	}
	target := p.savedProfile
	if target == "" {
		target = quietProfileUnrestricted
	}
	err := setQuietHoursProfile(target)
	p.suppressedByUs = false
	p.savedProfile = ""
	p.suppressMu.Unlock()
	if pctx != nil {
		if err != nil {
			pctx.Logf("quiet hours shutdown restore failed: %v", err)
		} else {
			pctx.Logf("PC toasts restored on shutdown (Focus Assist -> %s)", target)
		}
	}
}

func (p *winNotifyPlugin) syncToasts(pctx plugin.PCContext) {
	rows, err := queryWindowsToasts()
	if err != nil {
		return
	}

	activeIDs := make(map[int64]struct{}, len(rows))
	for _, r := range rows {
		activeIDs[r.ID] = struct{}{}
	}

	p.mu.Lock()
	var toDismiss []int64
	for id := range p.pushed {
		if _, stillThere := activeIDs[id]; !stillThere {
			toDismiss = append(toDismiss, id)
			delete(p.pushed, id)
		}
	}

	var newlyArrived []winToastRow
	for _, r := range rows {
		if _, ok := p.seen[r.ID]; !ok {
			p.pushed[r.ID] = struct{}{}
			newlyArrived = append(newlyArrived, r)
		}
	}
	// Replace seen with currently active IDs so dismissed Windows toast IDs are immediately pruned.
	p.seen = activeIDs
	p.mu.Unlock()

	for _, id := range toDismiss {
		pctx.DismissNotify(fmt.Sprintf("win-%d", id))
	}

	for _, r := range newlyArrived {
		pt := parseToastXML(r.Payload)
		if pt.Title == "" && pt.Body == "" {
			continue
		}
		source := lookupAppDisplayName(r.PrimaryID)
		if source == "" {
			source = formatAppSource(r.PrimaryID)
		} else {
			source = strings.ToUpper(source)
		}
		clickPayload := protocol.MustMarshal(activateReq{
			ID:             r.ID,
			PrimaryID:      r.PrimaryID,
			Title:          pt.Title,
			Launch:         pt.Launch,
			ActivationType: pt.ActivationType,
		})

		var actions []protocol.NotifyAction
		for i, a := range pt.Actions {
			if i >= 2 {
				break
			}
			actions = append(actions, protocol.NotifyAction{
				Label:  a.Content,
				Plugin: p.ID(),
				Action: "activate",
				Payload: protocol.MustMarshal(activateReq{
					ID:             r.ID,
					PrimaryID:      r.PrimaryID,
					Title:          pt.Title,
					Launch:         pt.Launch,
					ActivationType: a.ActivationType,
					ButtonLabel:    a.Content,
					Arguments:      a.Arguments,
				}),
			})
		}

		pctx.Logf("pushing toast id=%d source=%q title=%q", r.ID, source, pt.Title)
		pctx.PushNotify(protocol.Notification{
			ID:         fmt.Sprintf("win-%d", r.ID),
			Plugin:     p.ID(),
			Source:     source,
			Title:      pt.Title,
			Body:       pt.Body,
			Level:      "info",
			DurationMs: 8000,
			Click: &protocol.NotifyAction{
				Plugin:  p.ID(),
				Action:  "activate",
				Payload: clickPayload,
			},
			Actions:   actions,
			Timestamp: time.Now().UnixMilli(),
		})
	}
}

func (p *winNotifyPlugin) HandleAction(ctx context.Context, action string, payload json.RawMessage) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("win-notify is only supported on Windows")
	}

	switch action {
	case "activate":
		var req activateReq
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid activate payload: %w", err)
		}
		method, err := activateWindowsToast(ctx, req)
		if p.pctx != nil {
			if err != nil {
				p.pctx.Logf("activate id=%d primaryId=%q launchLen=%d err=%v", req.ID, req.PrimaryID, len(req.Launch), err)
			} else {
				p.pctx.Logf("activate id=%d primaryId=%q launchLen=%d -> %s", req.ID, req.PrimaryID, len(req.Launch), method)
			}
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "method": method}, nil

	case "set_suppress":
		var req struct {
			Enabled         bool  `json:"enabled"`
			RequirePresence *bool `json:"requirePresence,omitempty"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid set_suppress payload: %w", err)
		}
		p.suppressMu.Lock()
		p.suppressEnabled = req.Enabled
		if req.RequirePresence != nil {
			p.requirePresence = *req.RequirePresence
		}
		p.suppressMu.Unlock()
		st := p.reconcileSuppress(p.pctx)
		return st, nil

	case "presence_heartbeat":
		var req struct {
			Present bool `json:"present"`
			TTLSec  int  `json:"ttlSec,omitempty"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid presence_heartbeat payload: %w", err)
		}
		ttl := req.TTLSec
		if ttl <= 0 {
			ttl = 25
		}
		if ttl > 120 {
			ttl = 120
		}
		p.suppressMu.Lock()
		if req.Present {
			p.presenceLeaseUntil = time.Now().Add(time.Duration(ttl) * time.Second)
		} else {
			p.presenceLeaseUntil = time.Time{}
		}
		p.suppressMu.Unlock()
		st := p.reconcileSuppress(p.pctx)
		return st, nil

	case "test_toast":
		var req struct {
			Title  string `json:"title"`
			Body   string `json:"body"`
			Launch string `json:"launch"`
		}
		_ = json.Unmarshal(payload, &req)
		if req.Title == "" {
			req.Title = "SideCenter 通知镜像测试"
		}
		if req.Body == "" {
			req.Body = "点击副屏弹窗即可在电脑端触发对应点击操作"
		}
		if err := sendTestWindowsToast(ctx, req.Title, req.Body, req.Launch); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil

	default:
		return nil, fmt.Errorf("unsupported win-notify action: %s", action)
	}
}

func parseToastXML(data []byte) parsedToast {
	var out parsedToast
	if len(data) == 0 {
		return out
	}

	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var texts []string
	var inText bool
	var curText strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			switch name {
			case "toast":
				for _, attr := range t.Attr {
					switch strings.ToLower(attr.Name.Local) {
					case "launch":
						out.Launch = attr.Value
					case "activationtype":
						out.ActivationType = attr.Value
					}
				}
			case "text":
				inText = true
				curText.Reset()
			case "action":
				var spec toastActionSpec
				var placement string
				for _, attr := range t.Attr {
					switch strings.ToLower(attr.Name.Local) {
					case "content":
						spec.Content = strings.TrimSpace(attr.Value)
					case "arguments":
						spec.Arguments = attr.Value
					case "activationtype":
						spec.ActivationType = attr.Value
					case "placement":
						placement = attr.Value
					}
				}
				// Skip Windows gear/context-menu items (e.g. "Disable notifications", "Notification settings")
				// and system-internal actions (dismiss/snooze).
				if spec.Content != "" &&
					!strings.EqualFold(placement, "contextmenu") &&
					!strings.EqualFold(spec.ActivationType, "system") {
					out.Actions = append(out.Actions, spec)
				}
			}
		case xml.CharData:
			if inText {
				curText.Write(t)
			}
		case xml.EndElement:
			if strings.ToLower(t.Name.Local) == "text" && inText {
				inText = false
				s := strings.TrimSpace(curText.String())
				if s != "" {
					texts = append(texts, s)
				}
			}
		}
	}

	if len(texts) > 0 {
		out.Title = texts[0]
	}
	if len(texts) > 1 {
		out.Body = strings.Join(texts[1:], "\n")
	}
	return out
}

func formatAppSource(primaryID string) string {
	s := strings.TrimSpace(primaryID)
	if s == "" {
		return "WINDOWS"
	}
	// Strip executable path if present (e.g. C:\Program Files\...\WeChat.exe -> WeChat)
	if idx := strings.LastIndexAny(s, `\/`); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.TrimSuffix(s, ".exe")
	s = strings.TrimSuffix(s, ".EXE")

	// Strip UWP package suffix (e.g. Microsoft.WindowsStore_8wekyb3d8bbwe!App -> Microsoft.WindowsStore)
	if bang := strings.IndexByte(s, '!'); bang >= 0 {
		left := s[:bang]
		right := s[bang+1:]
		if right != "" && !strings.EqualFold(right, "App") {
			s = right
		} else {
			s = left
		}
	}
	if under := strings.IndexByte(s, '_'); under > 0 && len(s)-under >= 12 {
		s = s[:under]
	}

	// Pick the most meaningful dot segment (e.g. com.squirrel.Discord.Discord -> Discord)
	parts := strings.Split(s, ".")
	if len(parts) > 1 {
		last := parts[len(parts)-1]
		if strings.EqualFold(last, "desktop") || strings.EqualFold(last, "app") || strings.EqualFold(last, "main-gui") {
			if len(parts) >= 2 {
				s = parts[len(parts)-2]
			}
		} else {
			s = last
		}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "WINDOWS"
	}
	return strings.ToUpper(s)
}
