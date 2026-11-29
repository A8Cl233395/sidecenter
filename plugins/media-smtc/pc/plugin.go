package pc

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
)

//go:embed smtc_worker.ps1
var smtcWorkerScript string

// MediaState represents the live Windows SMTC media state published by PC Agent.
type MediaState struct {
	HasSession  bool    `json:"hasSession"`
	SongID      string  `json:"songId,omitempty"`
	Source      string  `json:"source,omitempty"` // "netease" or "smtc"
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	AppID       string  `json:"appId"`
	Status      string  `json:"status"`
	PositionSec       float64 `json:"positionSec"`
	PositionUpdatedAt int64   `json:"positionUpdatedAt,omitempty"`
	DurationSec       float64 `json:"durationSec"`
	PlaybackRate      float64 `json:"playbackRate,omitempty"`
	Thumbnail         string  `json:"thumbnail,omitempty"`
	UpdatedAt         int64   `json:"updatedAt"`
}

type smtcPlugin struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
	pcCtx   plugin.PCContext
	lastRaw string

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

	if err := p.ensureWorker(ctx); err != nil {
		pctx.Logf("failed to start SMTC worker: %v", err)
	}

	for {
		// Sleep when no Web Display is connected.
		if !pctx.WaitDisplays(ctx) {
			p.stopWorker()
			return ctx.Err()
		}
		// Force fresh publish on wake.
		p.lastRaw = ""
		p.ncmMisses = 0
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
				p.stopWorker()
				return ctx.Err()
			}
		}
		ticker.Stop()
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

	line, err := p.roundTrip(ctx, "action:"+action)
	if err != nil {
		return nil, err
	}
	var resp struct {
		OK    bool        `json:"ok"`
		Error string      `json:"error"`
		State *MediaState `json:"state"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return nil, fmt.Errorf("invalid worker response: %w", err)
	}
	if resp.State != nil {
		p.enrichState(resp.State)
		resp.State.UpdatedAt = time.Now().UnixMilli()
		if p.pcCtx != nil {
			p.pcCtx.PublishState(resp.State)
		}
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "media action rejected by player"
		}
		return nil, errors.New(resp.Error)
	}
	return map[string]any{"action": action, "ok": true}, nil
}

func (p *smtcPlugin) pollAndPublish(ctx context.Context) {
	line, err := p.roundTrip(ctx, "poll")
	if err != nil {
		return
	}
	// Only publish when the raw SMTC snapshot changes (track/status/seek/rate/display wake),
	// OR when a recent NetEase track change missed webdb.dat (NetEase flushes historyTracks
	// slightly after updating SMTC, while its SMTC position stays 0 so raw snapshots stay identical).
	sameRaw := line == p.lastRaw
	needsNeteaseRetry := p.ncmKey != "" && p.ncmTrack == nil && p.ncmMisses < maxNeteaseLookupRetries
	if sameRaw && !needsNeteaseRetry {
		return
	}
	var st MediaState
	if err := json.Unmarshal([]byte(line), &st); err != nil {
		return
	}
	p.lastRaw = line
	p.enrichState(&st)
	if sameRaw && p.ncmTrack == nil {
		// Retry still missed webdb.dat; skip republishing identical state.
		return
	}
	st.UpdatedAt = time.Now().UnixMilli()
	if p.pcCtx != nil {
		p.pcCtx.PublishState(st)
	}
}

// enrichState extrapolates SMTC timeline position to "now" and fills in missing
// Album, CoverURL, SongID, Duration, and Playback Position for NetEase Cloud Music 3.x.
func (p *smtcPlugin) enrichState(st *MediaState) {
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

func (p *smtcPlugin) ensureWorker(ctx context.Context) error {
	if p.cmd != nil && p.stdin != nil && p.scanner != nil {
		return nil
	}
	// Windows PowerShell 5.1 has built-in WinRT support without external modules.
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", smtcWorkerScript,
	)
	hideChildWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	p.cmd = cmd
	p.stdin = stdin
	p.scanner = scanner
	return nil
}

func (p *smtcPlugin) stopWorker() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stdin != nil {
		_, _ = io.WriteString(p.stdin, "quit\n")
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
		p.cmd = nil
	}
	p.scanner = nil
}

func (p *smtcPlugin) roundTrip(ctx context.Context, req string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.ensureWorker(ctx); err != nil {
		return "", err
	}
	if _, err := io.WriteString(p.stdin, req+"\n"); err != nil {
		p.resetWorkerLocked()
		return "", err
	}
	for p.scanner.Scan() {
		line := strings.TrimSpace(p.scanner.Text())
		if strings.HasPrefix(line, "{") {
			return line, nil
		}
	}
	err := p.scanner.Err()
	p.resetWorkerLocked()
	if err == nil {
		err = io.EOF
	}
	return "", err
}

func (p *smtcPlugin) resetWorkerLocked() {
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
		p.cmd = nil
	}
	p.scanner = nil
}
