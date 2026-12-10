package pc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
)

// MediaState represents the live Windows SMTC media state published by PC Agent.
type MediaState struct {
	HasSession        bool    `json:"hasSession"`
	SongID            string  `json:"songId,omitempty"`
	Source            string  `json:"source,omitempty"` // "netease" or "smtc"
	Title             string  `json:"title"`
	Artist            string  `json:"artist"`
	Album             string  `json:"album"`
	AppID             string  `json:"appId"`
	Status            string  `json:"status"`
	PositionSec       float64 `json:"positionSec"`
	PositionUpdatedAt int64   `json:"positionUpdatedAt,omitempty"`
	DurationSec       float64 `json:"durationSec"`
	PlaybackRate      float64 `json:"playbackRate,omitempty"`
	Thumbnail         string  `json:"thumbnail,omitempty"`
	UpdatedAt         int64   `json:"updatedAt"`
}

type smtcPlugin struct {
	mu      sync.Mutex
	client  *smtcClient
	pcCtx   plugin.PCContext
	hasLast bool
	lastRaw MediaState

	// Cached NetEase 3.x enrichment + local playback clock (when SMTC timeline is 0)
	ncmKey        string
	ncmTrack      *neteaseTrack
	ncmMisses     int
	estPosSec     float64
	lastTickTime  time.Time
	lastPlayState string
}

const maxNeteaseLookupRetries = 8

func init() {
	plugin.RegisterPC(&smtcPlugin{})
}

func (p *smtcPlugin) ID() string { return "media-smtc" }

func (p *smtcPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	p.pcCtx = pctx
	if runtime.GOOS != "windows" {
		pctx.Logf("SMTC is only supported on Windows; publishing idle state")
		pctx.PublishState(MediaState{HasSession: false, Status: "Unsupported OS", UpdatedAt: time.Now().UnixMilli()})
		<-ctx.Done()
		return ctx.Err()
	}

	defer p.closeClient()

	for {
		// Sleep completely when no Web Display is connected.
		if !pctx.WaitDisplays(ctx) {
			return ctx.Err()
		}
		// Force fresh publish on wake.
		p.mu.Lock()
		p.hasLast = false
		p.ncmMisses = 0
		p.mu.Unlock()
		p.pollAndPublish(ctx)

		ticker := time.NewTicker(1 * time.Second)
		for pctx.HasDisplays() {
			select {
			case <-ticker.C:
				if !pctx.HasDisplays() {
					break
				}
				p.pollAndPublish(ctx)
			case <-ctx.Done():
				ticker.Stop()
				return ctx.Err()
			}
		}
		ticker.Stop()
		p.closeClient()
	}
}

func (p *smtcPlugin) HandleAction(ctx context.Context, action string, _ json.RawMessage) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("SMTC is only supported on Windows")
	}
	switch action {
	case "play_pause", "play", "pause", "next", "prev":
	default:
		return nil, fmt.Errorf("unsupported media-smtc action: %s", action)
	}

	cli := p.getClient()
	ok, st, err := cli.Action(ctx, action)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	p.lastRaw = st
	p.hasLast = true
	p.enrichStateLocked(&st)
	p.mu.Unlock()

	st.UpdatedAt = time.Now().UnixMilli()
	if p.pcCtx != nil {
		p.pcCtx.PublishState(st)
	}
	if !ok {
		return nil, errors.New("media action rejected by player")
	}
	return map[string]any{"action": action, "ok": true}, nil
}

func (p *smtcPlugin) pollAndPublish(ctx context.Context) {
	cli := p.getClient()
	st, err := cli.Poll(ctx)
	if err != nil {
		return
	}

	p.mu.Lock()
	// Only publish when the raw SMTC snapshot changes (track/status/seek/rate/display wake),
	// OR when a recent NetEase track change missed webdb.dat (NetEase flushes historyTracks
	// slightly after updating SMTC, while its SMTC position stays 0 so raw snapshots stay identical).
	sameRaw := p.hasLast && st == p.lastRaw
	needsNeteaseRetry := p.ncmKey != "" && p.ncmTrack == nil && p.ncmMisses < maxNeteaseLookupRetries
	if sameRaw && !needsNeteaseRetry {
		p.mu.Unlock()
		return
	}
	p.lastRaw = st
	p.hasLast = true
	p.enrichStateLocked(&st)
	skipPublish := sameRaw && p.ncmTrack == nil
	p.mu.Unlock()

	if skipPublish {
		// Retry still missed webdb.dat; skip republishing identical state.
		return
	}
	st.UpdatedAt = time.Now().UnixMilli()
	if p.pcCtx != nil {
		p.pcCtx.PublishState(st)
	}
}

// enrichStateLocked extrapolates SMTC timeline position to "now" and fills in missing
// Album, CoverURL, SongID, Duration, and Playback Position for NetEase Cloud Music 3.x.
func (p *smtcPlugin) enrichStateLocked(st *MediaState) {
	now := time.Now()
	if !st.HasSession {
		p.ncmKey = ""
		p.ncmTrack = nil
		p.ncmMisses = 0
		p.estPosSec = 0
		p.lastTickTime = time.Time{}
		p.lastPlayState = ""
		st.PositionUpdatedAt = 0
		return
	}

	rate := st.PlaybackRate
	if rate <= 0 {
		rate = 1
		st.PlaybackRate = 1
	}

	// Extrapolate SMTC anchor position to current time when playing.
	if st.Status == "Playing" && st.PositionUpdatedAt > 0 && (st.DurationSec > 0 || st.PositionSec > 0) {
		elapsed := float64(now.UnixMilli()-st.PositionUpdatedAt) / 1000.0
		if elapsed > 0 {
			st.PositionSec += elapsed * rate
			if st.DurationSec > 0 && st.PositionSec > st.DurationSec {
				st.PositionSec = st.DurationSec
			}
		}
	}
	st.PositionUpdatedAt = 0

	if !isNeteaseApp(st.AppID) {
		p.ncmKey = ""
		p.ncmTrack = nil
		p.ncmMisses = 0
		st.Source = "smtc"
		return
	}

	st.Source = "netease"
	key := st.Artist + "|" + st.Title
	trackChanged := key != p.ncmKey
	if trackChanged {
		p.ncmKey = key
		p.ncmTrack = nil
		p.ncmMisses = 0
		p.estPosSec = 0
		p.lastTickTime = now
	}

	if p.ncmTrack == nil && p.ncmMisses < maxNeteaseLookupRetries {
		if t, ok := lookupNeteaseTrack(st.Title); ok {
			p.ncmTrack = t
			p.ncmMisses = 0
			// Seed playback position from NetEase's exact playtime timestamp if recent.
			elapsed := float64(now.UnixMilli()-t.PlaytimeMs) / 1000.0
			if elapsed >= 0 && (t.DurationSec <= 0 || elapsed <= t.DurationSec) {
				p.estPosSec = elapsed
			} else {
				p.estPosSec = 0
			}
			p.lastTickTime = now
		} else {
			p.ncmMisses++
		}
	}

	if p.ncmTrack != nil {
		st.SongID = p.ncmTrack.SongID
		if st.Album == "" {
			st.Album = p.ncmTrack.Album
		}
		if p.ncmTrack.CoverURL != "" {
			st.Thumbnail = p.ncmTrack.CoverURL
		}
		if st.DurationSec <= 0 && p.ncmTrack.DurationSec > 0 {
			st.DurationSec = p.ncmTrack.DurationSec
		}
	}

	// If SMTC reports 0 position (NetEase 3.x quirk), drive position via local Playing/Paused clock.
	if st.PositionSec <= 0 && st.DurationSec > 0 {
		if !p.lastTickTime.IsZero() && p.lastPlayState == "Playing" {
			dt := now.Sub(p.lastTickTime).Seconds()
			if dt > 0 {
				p.estPosSec += dt * rate
				if p.estPosSec > st.DurationSec {
					p.estPosSec = st.DurationSec
				}
			}
		}
		st.PositionSec = p.estPosSec
	}
	p.lastTickTime = now
	p.lastPlayState = st.Status
}

func (p *smtcPlugin) getClient() *smtcClient {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil {
		p.client = newSMTCClient()
	}
	return p.client
}

func (p *smtcPlugin) closeClient() {
	p.mu.Lock()
	cli := p.client
	p.client = nil
	p.mu.Unlock()
	if cli != nil {
		cli.Close()
	}
}
