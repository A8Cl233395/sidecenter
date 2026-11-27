package pc

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"sidecenter/pkg/plugin"
)

const (
	oopzWSURL              = "ws://127.0.0.1:10274"
	oopzWSSubprotocol      = "screen.share"
	oopzOverlaySubprotocol = "overlay.oopz"
	maxTrackedMembers      = 64
	maxUserCache           = 128
	maxAvatarDataCache     = 64
	maxAvatarFileBytes     = 96 * 1024
	maxAreaNicknames       = 512
	actionConfirmWait      = 1500 * time.Millisecond
	fileSyncQuietAfter     = 2 * time.Second
)

// OopzMember represents one online participant in the current voice channel.
type OopzMember struct {
	UID     string `json:"uid"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar,omitempty"`
	IsSelf  bool   `json:"isSelf,omitempty"`
	Talking bool   `json:"talking,omitempty"`
	Muted   bool   `json:"muted,omitempty"`
}

// OopzState is published to Hub & Web Displays.
type OopzState struct {
	Connected        bool         `json:"connected"`
	MicEnabled       bool         `json:"micEnabled"`
	HeadphoneEnabled bool         `json:"headphoneEnabled"`
	MicForbidden     bool         `json:"micForbidden,omitempty"`
	Talking          bool         `json:"talking,omitempty"`
	InChannel        bool         `json:"inChannel"`
	AreaID           string       `json:"areaId,omitempty"`
	ChannelID        string       `json:"channelId,omitempty"`
	ActiveNum        int          `json:"activeNum"`
	Members          []OopzMember `json:"members"`
	UpdatedAt        int64        `json:"updatedAt"`
}

type cachedUser struct {
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

type overlayMember struct {
	UID     string
	Name    string
	Avatar  string
	Talking bool
	Muted   bool
}

type cachedAvatarData struct {
	ModTime int64
	Size    int64
	DataURI string
}

type oopzPlugin struct {
	mu               sync.Mutex
	writeMu          sync.Mutex
	pctx             plugin.PCContext
	wsConn           *websocket.Conn
	connected        bool
	selfUID          string
	micEnabled       bool
	headphoneEnabled bool
	micForbidden     bool
	talking          bool
	lastWSMicAt      time.Time
	lastWSHPAt       time.Time
	audioFileMod     time.Time

	inChannel       bool
	areaID          string
	channelID       string
	activeNum       int
	memberOrder     []string
	memberSet       map[string]struct{}
	overlayMembers  []overlayMember
	pendingRemoteID string

	userCache       map[string]cachedUser
	userCacheLoaded bool
	avatarDataCache map[string]cachedAvatarData
	areaNicknames   map[string]map[string]string

	logPath   string
	logOffset int64

	micWaiters []chan bool
	hpWaiters  []chan bool

	lastPub string
}

func init() {
	plugin.RegisterPC(&oopzPlugin{
		micEnabled:       true,
		headphoneEnabled: true,
		memberSet:        make(map[string]struct{}),
		userCache:        make(map[string]cachedUser),
		avatarDataCache:  make(map[string]cachedAvatarData),
		areaNicknames:    make(map[string]map[string]string),
	})
}

func (p *oopzPlugin) ID() string { return "oopz" }

func (p *oopzPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	p.pctx = pctx
	if runtime.GOOS != "windows" {
		<-ctx.Done()
		return ctx.Err()
	}

	// Gate both local WebSockets and log/file sync on WaitDisplays so PC uses ~0% CPU
	// and opens 0 sockets/timers whenever no Web Display is active.
	for {
		if !pctx.WaitDisplays(ctx) {
			return ctx.Err()
		}

		sessCtx, cancelSess := context.WithCancel(ctx)
		wsDone := make(chan struct{})
		go func() {
			defer close(wsDone)
			for sessCtx.Err() == nil {
				err := p.runWSLoop(sessCtx)
				if err != nil && !errors.Is(err, context.Canceled) {
					p.onWSDisconnected()
				}
				select {
				case <-time.After(3 * time.Second):
				case <-sessCtx.Done():
					return
				}
			}
		}()

		overlayDone := make(chan struct{})
		go func() {
			defer close(overlayDone)
			for sessCtx.Err() == nil {
				err := p.runOverlayWSLoop(sessCtx)
				if err != nil && !errors.Is(err, context.Canceled) {
					p.clearOverlayMembers()
				}
				select {
				case <-time.After(3 * time.Second):
				case <-sessCtx.Done():
					return
				}
			}
		}()

		p.bootstrapLocalState()
		p.publishState(true)

		ticker := time.NewTicker(1 * time.Second)
		for pctx.HasDisplays() {
			select {
			case <-ticker.C:
				p.syncLogTail()
				p.syncAudioSettingFile(false)
			case <-ctx.Done():
				ticker.Stop()
				cancelSess()
				<-wsDone
				<-overlayDone
				return ctx.Err()
			}
		}
		ticker.Stop()

		cancelSess()
		<-wsDone
		<-overlayDone
		p.onWSDisconnected()
	}
}

func (p *oopzPlugin) HandleAction(ctx context.Context, action string, payload json.RawMessage) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("oopz plugin is only supported on Windows")
	}

	switch action {
	case "set_mic", "toggle_mic":
		var target bool
		if action == "toggle_mic" {
			p.mu.Lock()
			target = !(p.micEnabled && p.headphoneEnabled)
			p.mu.Unlock()
		} else {
			var req struct {
				Enabled *bool `json:"enabled"`
			}
			if err := json.Unmarshal(payload, &req); err != nil {
				return nil, fmt.Errorf("invalid set_mic payload: %w", err)
			}
			if req.Enabled == nil {
				p.mu.Lock()
				target = !(p.micEnabled && p.headphoneEnabled)
				p.mu.Unlock()
			} else {
				target = *req.Enabled
			}
		}
		confirmed, err := p.sendMicEnabled(ctx, target)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "micEnabled": confirmed}, nil

	case "set_headphone", "toggle_headphone":
		var target bool
		if action == "toggle_headphone" {
			p.mu.Lock()
			target = !p.headphoneEnabled
			p.mu.Unlock()
		} else {
			var req struct {
				Enabled *bool `json:"enabled"`
			}
			if err := json.Unmarshal(payload, &req); err != nil {
				return nil, fmt.Errorf("invalid set_headphone payload: %w", err)
			}
			if req.Enabled == nil {
				p.mu.Lock()
				target = !p.headphoneEnabled
				p.mu.Unlock()
			} else {
				target = *req.Enabled
			}
		}
		confirmed, err := p.sendHeadphoneEnabled(ctx, target)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "headphoneEnabled": confirmed}, nil

	default:
		return nil, fmt.Errorf("unsupported oopz action: %s", action)
	}
}

func (p *oopzPlugin) sendMicEnabled(ctx context.Context, enabled bool) (bool, error) {
	p.mu.Lock()
	conn := p.wsConn
	if conn == nil || !p.connected {
		p.mu.Unlock()
		return false, errors.New("oopz is not running")
	}
	waitCh := make(chan bool, 1)
	p.micWaiters = append(p.micWaiters, waitCh)
	p.mu.Unlock()

	defer p.removeMicWaiter(waitCh)

	msg := map[string]any{
		"cmd":     "update_mic_enabled",
		"enabled": enabled,
	}
	if err := p.writeWSJSON(conn, msg); err != nil {
		return false, fmt.Errorf("send update_mic_enabled: %w", err)
	}

	timer := time.NewTimer(actionConfirmWait)
	defer timer.Stop()
	select {
	case actual := <-waitCh:
		return actual, nil
	case <-timer.C:
		// If OOPZ didn't broadcast back (e.g. already at requested value), return authoritative state.
		p.mu.Lock()
		actual := p.micEnabled
		p.mu.Unlock()
		return actual, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (p *oopzPlugin) sendHeadphoneEnabled(ctx context.Context, enabled bool) (bool, error) {
	p.mu.Lock()
	conn := p.wsConn
	if conn == nil || !p.connected {
		p.mu.Unlock()
		return false, errors.New("oopz is not running")
	}
	waitCh := make(chan bool, 1)
	p.hpWaiters = append(p.hpWaiters, waitCh)
	p.mu.Unlock()

	defer p.removeHPWaiter(waitCh)

	msg := map[string]any{
		"cmd":     "update_headphone_enabled",
		"enabled": enabled,
	}
	if err := p.writeWSJSON(conn, msg); err != nil {
		return false, fmt.Errorf("send update_headphone_enabled: %w", err)
	}

	timer := time.NewTimer(actionConfirmWait)
	defer timer.Stop()
	select {
	case actual := <-waitCh:
		return actual, nil
	case <-timer.C:
		p.mu.Lock()
		actual := p.headphoneEnabled
		p.mu.Unlock()
		return actual, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (p *oopzPlugin) removeMicWaiter(target chan bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, ch := range p.micWaiters {
		if ch == target {
			p.micWaiters = append(p.micWaiters[:i], p.micWaiters[i+1:]...)
			break
		}
	}
}

func (p *oopzPlugin) removeHPWaiter(target chan bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, ch := range p.hpWaiters {
		if ch == target {
			p.hpWaiters = append(p.hpWaiters[:i], p.hpWaiters[i+1:]...)
			break
		}
	}
}

func (p *oopzPlugin) writeWSJSON(conn *websocket.Conn, v any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	return conn.WriteJSON(v)
}

func (p *oopzPlugin) runWSLoop(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 2 * time.Second,
		Subprotocols:     []string{oopzWSSubprotocol},
	}
	conn, _, err := dialer.DialContext(ctx, oopzWSURL, http.Header{})
	if err != nil {
		return err
	}

	p.mu.Lock()
	p.wsConn = conn
	p.connected = true
	p.logOffset = 0
	p.inChannel = false
	p.areaID = ""
	p.channelID = ""
	p.activeNum = 0
	p.memberOrder = nil
	p.memberSet = make(map[string]struct{})
	p.mu.Unlock()

	// Refresh local audioSetting, profile, and replay current session log right after connecting.
	p.ensureOverlayStub()
	p.bootstrapLocalState()
	p.publishState(false)
	p.pctx.Logf("connected to Oopz local WebSocket: %s", oopzWSURL)

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer func() {
		close(done)
		_ = conn.Close()
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		p.handleWSMessage(data)
	}
}

func (p *oopzPlugin) onWSDisconnected() {
	p.mu.Lock()
	wasConnected := p.connected
	p.wsConn = nil
	p.connected = false
	p.talking = false
	p.micForbidden = false
	p.inChannel = false
	p.areaID = ""
	p.channelID = ""
	p.activeNum = 0
	p.memberOrder = nil
	p.memberSet = make(map[string]struct{})
	p.overlayMembers = nil
	p.mu.Unlock()

	if wasConnected {
		p.publishState(false)
	}
}

func (p *oopzPlugin) clearOverlayMembers() {
	p.mu.Lock()
	had := len(p.overlayMembers) > 0
	p.overlayMembers = nil
	p.mu.Unlock()
	if had {
		p.publishState(false)
	}
}

func (p *oopzPlugin) runOverlayWSLoop(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 2 * time.Second,
		Subprotocols:     []string{oopzOverlaySubprotocol},
	}
	conn, _, err := dialer.DialContext(ctx, oopzWSURL, http.Header{})
	if err != nil {
		return err
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer func() {
		close(done)
		_ = conn.Close()
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		p.handleOverlayWSMessage(data)
	}
}

func (p *oopzPlugin) handleOverlayWSMessage(raw []byte) {
	var env struct {
		Cmd     string `json:"cmd"`
		Visible *bool  `json:"visible"`
		Members []struct {
			UID     string `json:"uid"`
			Name    string `json:"name"`
			Avatar  string `json:"avatar"`
			Talking bool   `json:"talking"`
			Muted   bool   `json:"muted"`
		} `json:"members"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return
	}
	if env.Cmd != "members" {
		return
	}

	list := make([]overlayMember, 0, len(env.Members))
	for _, m := range env.Members {
		if len(list) >= maxTrackedMembers {
			break
		}
		name := strings.TrimSpace(m.Name)
		if name == "" && m.UID == "" {
			continue
		}
		list = append(list, overlayMember{
			UID:     strings.TrimSpace(m.UID),
			Name:    name,
			Avatar:  strings.TrimSpace(m.Avatar),
			Talking: m.Talking,
			Muted:   m.Muted,
		})
	}

	cacheDirty := false
	p.mu.Lock()
	p.overlayMembers = list
	if len(list) > 0 && p.connected {
		p.inChannel = true
		if len(list) > p.activeNum {
			p.activeNum = len(list)
		}
	}
	for _, m := range list {
		uid := m.UID
		if uid == "" && m.Name != "" {
			uid = p.findUIDByNameLocked(m.Name)
		}
		if uid != "" {
			if p.upsertUserCacheLocked(uid, m.Name, m.Avatar) {
				cacheDirty = true
			}
		}
	}
	p.mu.Unlock()

	if cacheDirty {
		p.saveUserCacheToDisk()
	}
	p.publishState(false)
}

func (p *oopzPlugin) findUIDByNameLocked(name string) string {
	if name == "" {
		return ""
	}
	if p.areaID != "" {
		if am := p.areaNicknames[p.areaID]; am != nil {
			for uid, nick := range am {
				if nick == name {
					return uid
				}
			}
		}
	}
	for uid, cu := range p.userCache {
		if cu.Name == name {
			return uid
		}
	}
	return ""
}

func (p *oopzPlugin) upsertUserCacheLocked(uid, name, avatar string) bool {
	if uid == "" {
		return false
	}
	if len(p.userCache) >= maxUserCache {
		if _, exists := p.userCache[uid]; !exists {
			p.evictOneUserCacheLocked()
		}
	}
	prev := p.userCache[uid]
	next := cachedUser{
		Name:   nonEmpty(name, prev.Name),
		Avatar: nonEmpty(avatar, prev.Avatar),
	}
	if next != prev {
		p.userCache[uid] = next
		return true
	}
	return false
}

func (p *oopzPlugin) handleWSMessage(raw []byte) {
	var env struct {
		Cmd                   string `json:"cmd"`
		MicrophoneEnabled     *bool  `json:"microphoneEnabled"`
		HeadphoneEnabled      *bool  `json:"headphoneEnabled"`
		PersonIsTalking       *bool  `json:"personIsTalking"`
		MicrophoneIsForbidden *bool  `json:"microphoneIsForbidden"`
		Users                 []struct {
			UID    string `json:"uid"`
			Name   string `json:"name"`
			Avatar string `json:"avatar"`
		} `json:"users"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return
	}

	now := time.Now()
	changed := false

	switch env.Cmd {
	case "screen_share_mic_enabled":
		if env.MicrophoneEnabled != nil {
			val := *env.MicrophoneEnabled
			p.mu.Lock()
			if p.micEnabled != val {
				p.micEnabled = val
				changed = true
			}
			p.lastWSMicAt = now
			waiters := p.micWaiters
			p.micWaiters = nil
			p.mu.Unlock()
			for _, ch := range waiters {
				select {
				case ch <- val:
				default:
				}
			}
		}

	case "screen_share_headphone_enabled":
		if env.HeadphoneEnabled != nil {
			val := *env.HeadphoneEnabled
			p.mu.Lock()
			if p.headphoneEnabled != val {
				p.headphoneEnabled = val
				changed = true
			}
			p.lastWSHPAt = now
			waiters := p.hpWaiters
			p.hpWaiters = nil
			p.mu.Unlock()
			for _, ch := range waiters {
				select {
				case ch <- val:
				default:
				}
			}
		}

	case "screen_share_person_talking":
		if env.PersonIsTalking != nil {
			val := *env.PersonIsTalking
			p.mu.Lock()
			if p.talking != val {
				p.talking = val
				changed = true
			}
			p.mu.Unlock()
		}

	case "screen_share_mic_forbidden":
		if env.MicrophoneIsForbidden != nil {
			val := *env.MicrophoneIsForbidden
			p.mu.Lock()
			if p.micForbidden != val {
				p.micForbidden = val
				changed = true
			}
			p.mu.Unlock()
		}

	case "users_detail_updated":
		if len(env.Users) > 0 {
			cacheDirty := false
			p.mu.Lock()
			for _, u := range env.Users {
				if u.UID == "" {
					continue
				}
				if p.upsertUserCacheLocked(u.UID, u.Name, u.Avatar) {
					changed = true
					cacheDirty = true
				}
			}
			p.mu.Unlock()
			if cacheDirty {
				p.saveUserCacheToDisk()
			}
		}
	}

	if changed {
		p.publishState(false)
	}
}

func (p *oopzPlugin) evictOneUserCacheLocked() {
	for k := range p.userCache {
		if k != p.selfUID {
			delete(p.userCache, k)
			return
		}
	}
}

func (p *oopzPlugin) bootstrapLocalState() {
	p.loadUserCacheFromDisk()
	p.syncLogTail()
	p.ensureSelfUID()
	p.loadSelfProfile()
	p.loadAreaNicknames()
	p.syncAudioSettingFile(true)
}

func oopzUserCachePath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "sidecenter", "oopz_users.json")
}

func (p *oopzPlugin) loadUserCacheFromDisk() {
	p.mu.Lock()
	if p.userCacheLoaded {
		p.mu.Unlock()
		return
	}
	p.userCacheLoaded = true
	p.mu.Unlock()

	b, err := os.ReadFile(oopzUserCachePath())
	if err != nil {
		return
	}
	var disk map[string]cachedUser
	if err := json.Unmarshal(b, &disk); err != nil {
		return
	}
	p.mu.Lock()
	for uid, u := range disk {
		if uid == "" || (u.Name == "" && u.Avatar == "") {
			continue
		}
		if len(p.userCache) >= maxUserCache {
			break
		}
		if _, exists := p.userCache[uid]; !exists {
			p.userCache[uid] = u
		}
	}
	p.mu.Unlock()
}

func (p *oopzPlugin) saveUserCacheToDisk() {
	p.mu.Lock()
	snap := make(map[string]cachedUser, len(p.userCache))
	for uid, u := range p.userCache {
		// Never persist huge inline data URIs; only persist URLs or local paths.
		av := u.Avatar
		if strings.HasPrefix(av, "data:") {
			av = ""
		}
		if u.Name == "" && av == "" {
			continue
		}
		snap[uid] = cachedUser{Name: u.Name, Avatar: av}
	}
	p.mu.Unlock()

	path := oopzUserCachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, b, 0o600)
}

// resolveAvatar converts a raw avatar value (HTTPS URL, data URI, or local Windows
// cache path such as ...\screen_share_avatar_v0\<hash>.webp.png) into a browser-loadable
// URL or data URI. Returns "" if a local path cannot be read or is too large.
func (p *oopzPlugin) resolveAvatar(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:") {
		return raw
	}

	// Prefer the much smaller sibling .webp file when Oopz passes a .webp.png path
	// (e.g. 5 KB .webp vs 60-200 KB .webp.png).
	path := raw
	if strings.HasSuffix(lower, ".webp.png") {
		webpPath := raw[:len(raw)-4]
		if st, err := os.Stat(webpPath); err == nil && !st.IsDir() && st.Size() > 0 && st.Size() <= maxAvatarFileBytes {
			path = webpPath
		}
	}

	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxAvatarFileBytes {
		return ""
	}
	modUnix := st.ModTime().UnixNano()
	size := st.Size()

	p.mu.Lock()
	if cached, ok := p.avatarDataCache[path]; ok && cached.ModTime == modUnix && cached.Size == size {
		p.mu.Unlock()
		return cached.DataURI
	}
	p.mu.Unlock()

	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 || len(b) > maxAvatarFileBytes {
		return ""
	}

	mime := detectImageMIME(path, b)
	if mime == "" {
		return ""
	}
	dataURI := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)

	p.mu.Lock()
	if len(p.avatarDataCache) >= maxAvatarDataCache {
		for k := range p.avatarDataCache {
			delete(p.avatarDataCache, k)
			break
		}
	}
	p.avatarDataCache[path] = cachedAvatarData{
		ModTime: modUnix,
		Size:    size,
		DataURI: dataURI,
	}
	p.mu.Unlock()
	return dataURI
}

func detectImageMIME(path string, data []byte) string {
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(data) >= 8 && string(data[0:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	if len(data) >= 6 && (string(data[0:6]) == "GIF87a" || string(data[0:6]) == "GIF89a") {
		return "image/gif"
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".webp":
		return "image/webp"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func oopzRoamingBase() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(appData, "oopz")
}

func oopzLogDir() string {
	tmp := os.TempDir()
	return filepath.Join(tmp, "oopz", "log")
}

func (p *oopzPlugin) ensureSelfUID() {
	p.mu.Lock()
	uid := p.selfUID
	p.mu.Unlock()
	if uid != "" {
		return
	}

	// Scan %APPDATA%\oopz\<32-hex-uid>\audioSetting\audioSetting for the most recently modified user dir.
	base := oopzRoamingBase()
	if base == "" {
		return
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	var bestUID string
	var bestTime time.Time
	for _, e := range entries {
		if !e.IsDir() || !isHexUID(e.Name()) {
			continue
		}
		st, err := os.Stat(filepath.Join(base, e.Name(), "audioSetting", "audioSetting"))
		if err == nil && st.ModTime().After(bestTime) {
			bestTime = st.ModTime()
			bestUID = e.Name()
		}
	}
	if bestUID != "" {
		p.mu.Lock()
		if p.selfUID == "" {
			p.selfUID = bestUID
		}
		p.mu.Unlock()
	}
}

func isHexUID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (p *oopzPlugin) loadSelfProfile() {
	p.mu.Lock()
	uid := p.selfUID
	p.mu.Unlock()
	if uid == "" {
		return
	}

	path := filepath.Join(oopzRoamingBase(), uid, "user_detail_cache_key", "user_detail_cache_key")
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var outer struct {
		Raw string `json:"user_detail_cache_key"`
	}
	if err := json.Unmarshal(b, &outer); err != nil || outer.Raw == "" {
		return
	}
	var inner struct {
		Data struct {
			UID    string `json:"uid"`
			Name   string `json:"name"`
			Avatar string `json:"avatar"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(outer.Raw), &inner); err != nil {
		return
	}
	if inner.Data.UID == "" {
		inner.Data.UID = uid
	}
	if inner.Data.Name != "" || inner.Data.Avatar != "" {
		p.mu.Lock()
		p.userCache[inner.Data.UID] = cachedUser{
			Name:   inner.Data.Name,
			Avatar: inner.Data.Avatar,
		}
		p.mu.Unlock()
	}
}

func (p *oopzPlugin) loadAreaNicknames() {
	p.mu.Lock()
	uid := p.selfUID
	p.mu.Unlock()
	if uid == "" {
		return
	}
	path := filepath.Join(oopzRoamingBase(), uid, "Area_Nickname_Scope", "Area_Nickname_Map")
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var raw map[string]map[string]string
	if err := json.Unmarshal(b, &raw); err != nil {
		return
	}
	filtered := make(map[string]map[string]string)
	count := 0
	for area, m := range raw {
		for u, nick := range m {
			nick = strings.TrimSpace(nick)
			if nick == "" {
				continue
			}
			if count >= maxAreaNicknames {
				break
			}
			if filtered[area] == nil {
				filtered[area] = make(map[string]string)
			}
			filtered[area][u] = nick
			count++
		}
	}
	p.mu.Lock()
	p.areaNicknames = filtered
	p.mu.Unlock()
}

func (p *oopzPlugin) syncAudioSettingFile(force bool) {
	p.mu.Lock()
	uid := p.selfUID
	lastMod := p.audioFileMod
	p.mu.Unlock()
	if uid == "" {
		return
	}

	path := filepath.Join(oopzRoamingBase(), uid, "audioSetting", "audioSetting")
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	if !force && !st.ModTime().After(lastMod) {
		return
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc struct {
		Audio struct {
			MicrophoneEnabled *bool `json:"microphoneEnabled"`
			HeadsetEnabled    *bool `json:"headsetEnabled"`
		} `json:"audioSettingObject"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return
	}

	now := time.Now()
	changed := false
	p.mu.Lock()
	p.audioFileMod = st.ModTime()
	if doc.Audio.MicrophoneEnabled != nil {
		if force || now.Sub(p.lastWSMicAt) > fileSyncQuietAfter {
			if p.micEnabled != *doc.Audio.MicrophoneEnabled {
				p.micEnabled = *doc.Audio.MicrophoneEnabled
				changed = true
			}
		}
	}
	if doc.Audio.HeadsetEnabled != nil {
		if force || now.Sub(p.lastWSHPAt) > fileSyncQuietAfter {
			if p.headphoneEnabled != *doc.Audio.HeadsetEnabled {
				p.headphoneEnabled = *doc.Audio.HeadsetEnabled
				changed = true
			}
		}
	}
	p.mu.Unlock()

	if changed {
		p.publishState(false)
	}
}

func findLatestLogFile(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var bestPath string
	var bestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(bestTime) {
			bestTime = info.ModTime()
			bestPath = filepath.Join(dir, e.Name())
		}
	}
	return bestPath
}

func (p *oopzPlugin) syncLogTail() {
	latest := findLatestLogFile(oopzLogDir())
	if latest == "" {
		return
	}

	p.mu.Lock()
	curPath := p.logPath
	curOffset := p.logOffset
	connected := p.connected
	p.mu.Unlock()

	// If OOPZ switched to a newer log file (restart), reset channel state and read from 0.
	if latest != curPath {
		p.mu.Lock()
		p.logPath = latest
		p.logOffset = 0
		p.inChannel = false
		p.areaID = ""
		p.channelID = ""
		p.activeNum = 0
		p.memberOrder = nil
		p.memberSet = make(map[string]struct{})
		p.mu.Unlock()
		curPath = latest
		curOffset = 0
	}

	// Only replay channel membership when OOPZ is actually running (or to discover selfUID).
	st, err := os.Stat(curPath)
	if err != nil {
		return
	}
	if st.Size() < curOffset {
		curOffset = 0
	}
	if st.Size() == curOffset {
		return
	}

	f, err := os.Open(curPath)
	if err != nil {
		return
	}
	defer f.Close()

	if curOffset > 0 {
		if _, err := f.Seek(curOffset, io.SeekStart); err != nil {
			return
		}
	}

	reader := bufio.NewReaderSize(f, 32*1024)
	changed := false
	newOffset := curOffset
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			if err == nil {
				newOffset += int64(len(line))
				if p.parseLogLine(strings.TrimRight(line, "\r\n"), connected) {
					changed = true
				}
			} else {
				// Partial trailing line without newline: stop and retry on next tick.
				break
			}
		}
		if err != nil {
			break
		}
	}

	p.mu.Lock()
	p.logOffset = newOffset
	p.mu.Unlock()

	if changed {
		p.publishState(false)
	}
}

func (p *oopzPlugin) parseLogLine(line string, connected bool) bool {
	// Extract self UID from [version information] line:
	// ... || [version information]: ...||<uid>||<jwt>||...
	if idx := strings.Index(line, "[version information]:"); idx >= 0 {
		parts := strings.Split(line[idx:], "||")
		if len(parts) >= 2 {
			uid := strings.TrimSpace(parts[1])
			if isHexUID(uid) {
				p.mu.Lock()
				if p.selfUID != uid {
					p.selfUID = uid
				}
				p.mu.Unlock()
			}
		}
		return false
	}

	if !connected {
		return false
	}

	if idx := strings.Index(line, "PackageType.areaPersonEnter"); idx >= 0 {
		return p.handlePersonEnterLine(line[idx:])
	}
	if idx := strings.Index(line, "PackageType.areaPersonLeave"); idx >= 0 {
		return p.handlePersonLeaveLine(line[idx:])
	}
	if strings.Contains(line, "sdk.agora_io") {
		return p.handleAgoraLine(line)
	}
	return false
}

func (p *oopzPlugin) handleAgoraLine(line string) bool {
	// Example:
	// ... || sdk.agora_io | SEVERE |  onRemoteUserEnterRoom channelId: 01KX..._a isCurrentRoom: true remoteId: 127917198
	if idx := strings.Index(line, "onRemoteUserEnterRoom channelId:"); idx >= 0 {
		fields := strings.Fields(line[idx:])
		var ch, isCur, rid string
		for i := 0; i+1 < len(fields); i++ {
			switch fields[i] {
			case "channelId:":
				ch = strings.TrimSuffix(fields[i+1], "_a")
			case "isCurrentRoom:":
				isCur = fields[i+1]
			case "remoteId:":
				rid = fields[i+1]
			}
		}
		if isCur == "true" && ch != "" && rid != "" {
			p.mu.Lock()
			if p.inChannel && p.channelID == ch {
				p.pendingRemoteID = rid
			}
			p.mu.Unlock()
		}
		return false
	}

	// Example:
	// ... || sdk.agora_io | SEVERE |  found by userCommonIdToUid uid:3eac2905... remoteId:127917198
	if idx := strings.Index(line, "found by userCommonIdToUid"); idx >= 0 {
		fields := strings.Fields(line[idx:])
		var uid, rid string
		for _, f := range fields {
			if strings.HasPrefix(f, "uid:") {
				uid = strings.TrimPrefix(f, "uid:")
			} else if strings.HasPrefix(f, "remoteId:") {
				rid = strings.TrimPrefix(f, "remoteId:")
			}
		}
		if !isHexUID(uid) {
			return false
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.inChannel {
			return false
		}
		if p.pendingRemoteID != "" && rid != "" && p.pendingRemoteID != rid {
			return false
		}
		p.pendingRemoteID = ""
		if _, exists := p.memberSet[uid]; exists {
			return false
		}
		p.addMemberLocked(uid)
		if len(p.memberOrder) > p.activeNum {
			p.activeNum = len(p.memberOrder)
		}
		return true
	}

	return false
}

func extractJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return ""
	}
	return s[start : end+1]
}

func (p *oopzPlugin) handlePersonEnterLine(seg string) bool {
	raw := extractJSONObject(seg)
	if raw == "" {
		return false
	}
	var ev struct {
		Area        string   `json:"area"`
		Channel     string   `json:"channel"`
		Persons     []string `json:"persons"`
		FromChannel string   `json:"fromChannel"`
		ActiveNum   int      `json:"activeNum"`
	}
	if err := json.Unmarshal([]byte(raw), &ev); err != nil || ev.Channel == "" {
		return false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	selfIn := false
	for _, uid := range ev.Persons {
		if uid != "" && uid == p.selfUID {
			selfIn = true
			break
		}
	}

	if selfIn {
		sameChan := p.inChannel && p.channelID == ev.Channel
		p.inChannel = true
		p.areaID = ev.Area
		p.channelID = ev.Channel
		if !sameChan {
			p.memberOrder = nil
			p.memberSet = make(map[string]struct{})
		}
		for _, uid := range ev.Persons {
			p.addMemberLocked(uid)
		}
		if ev.ActiveNum > 0 {
			p.activeNum = ev.ActiveNum
		} else if p.activeNum < len(p.memberOrder) {
			p.activeNum = len(p.memberOrder)
		}
		return true
	}

	if !p.inChannel {
		return false
	}

	// Someone joined our current channel.
	if ev.Channel == p.channelID {
		for _, uid := range ev.Persons {
			p.addMemberLocked(uid)
		}
		if ev.ActiveNum > 0 {
			p.activeNum = ev.ActiveNum
		} else if len(p.memberOrder) > p.activeNum {
			p.activeNum = len(p.memberOrder)
		}
		return true
	}

	// Someone moved out of our current channel into another channel.
	if ev.FromChannel != "" && ev.FromChannel == p.channelID {
		removed := false
		for _, uid := range ev.Persons {
			if p.removeMemberLocked(uid) {
				removed = true
			}
		}
		if removed && p.activeNum > len(p.memberOrder) {
			p.activeNum--
		}
		return removed
	}

	return false
}

func (p *oopzPlugin) handlePersonLeaveLine(seg string) bool {
	raw := extractJSONObject(seg)
	if raw == "" {
		return false
	}
	var ev struct {
		Area      string   `json:"area"`
		Channel   string   `json:"channel"`
		Persons   []string `json:"persons"`
		ActiveNum int      `json:"activeNum"`
	}
	if err := json.Unmarshal([]byte(raw), &ev); err != nil || ev.Channel == "" {
		return false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.inChannel || ev.Channel != p.channelID {
		return false
	}

	for _, uid := range ev.Persons {
		if uid != "" && uid == p.selfUID {
			p.inChannel = false
			p.areaID = ""
			p.channelID = ""
			p.activeNum = 0
			p.talking = false
			p.memberOrder = nil
			p.memberSet = make(map[string]struct{})
			p.overlayMembers = nil
			return true
		}
	}

	for _, uid := range ev.Persons {
		p.removeMemberLocked(uid)
	}
	if ev.ActiveNum >= 0 {
		p.activeNum = ev.ActiveNum
	}
	if p.activeNum < len(p.memberOrder) {
		p.activeNum = len(p.memberOrder)
	}
	return true
}

func (p *oopzPlugin) addMemberLocked(uid string) {
	if uid == "" {
		return
	}
	if _, ok := p.memberSet[uid]; ok {
		return
	}
	if len(p.memberOrder) >= maxTrackedMembers {
		return
	}
	p.memberSet[uid] = struct{}{}
	p.memberOrder = append(p.memberOrder, uid)
}

func (p *oopzPlugin) removeMemberLocked(uid string) bool {
	if _, ok := p.memberSet[uid]; !ok {
		return false
	}
	delete(p.memberSet, uid)
	for i, id := range p.memberOrder {
		if id == uid {
			p.memberOrder = append(p.memberOrder[:i], p.memberOrder[i+1:]...)
			break
		}
	}
	return true
}

func (p *oopzPlugin) publishState(force bool) {
	if p.pctx == nil {
		return
	}
	if !force && !p.pctx.HasDisplays() {
		return
	}

	p.mu.Lock()
	var members []OopzMember
	if p.inChannel && len(p.overlayMembers) > 0 {
		// Oopz Game Overlay WebSocket provides all channel members with real names,
		// local avatar paths, and per-member talking/muted states.
		selfName := ""
		if p.selfUID != "" {
			if p.areaID != "" {
				if am := p.areaNicknames[p.areaID]; am != nil {
					selfName = am[p.selfUID]
				}
			}
			if selfName == "" {
				if cu, ok := p.userCache[p.selfUID]; ok {
					selfName = cu.Name
				}
			}
		}

		members = make([]OopzMember, 0, len(p.overlayMembers))
		for _, om := range p.overlayMembers {
			uid := om.UID
			if uid == "" && om.Name != "" {
				uid = p.findUIDByNameLocked(om.Name)
			}
			isSelf := (p.selfUID != "" && uid == p.selfUID) || (selfName != "" && om.Name == selfName)
			if isSelf && p.selfUID != "" {
				uid = p.selfUID
			}
			if uid == "" {
				uid = "ov:" + om.Name
			}
			name := om.Name
			if name == "" {
				if isSelf {
					name = "ME"
				} else if len(uid) >= 6 {
					name = "USER #" + strings.ToUpper(uid[:6])
				} else {
					name = uid
				}
			}
			avatar := om.Avatar
			if avatar == "" && uid != "" {
				if cu, ok := p.userCache[uid]; ok {
					avatar = cu.Avatar
				}
			}
			talking := om.Talking
			if isSelf && p.talking {
				talking = true
			}
			members = append(members, OopzMember{
				UID:     uid,
				Name:    name,
				Avatar:  avatar,
				IsSelf:  isSelf,
				Talking: talking,
				Muted:   om.Muted,
			})
		}
	} else {
		members = make([]OopzMember, 0, len(p.memberOrder))
		for _, uid := range p.memberOrder {
			isSelf := uid == p.selfUID
			name := ""
			avatar := ""
			if p.areaID != "" {
				if am := p.areaNicknames[p.areaID]; am != nil {
					name = am[uid]
				}
			}
			if cu, ok := p.userCache[uid]; ok {
				if name == "" {
					name = cu.Name
				}
				avatar = cu.Avatar
			}
			if name == "" {
				if isSelf {
					name = "ME"
				} else if len(uid) >= 6 {
					name = "USER #" + strings.ToUpper(uid[:6])
				} else {
					name = uid
				}
			}
			members = append(members, OopzMember{
				UID:     uid,
				Name:    name,
				Avatar:  avatar,
				IsSelf:  isSelf,
				Talking: isSelf && p.talking,
			})
		}
	}
	// Put self first, then preserve join/overlay order.
	sort.SliceStable(members, func(i, j int) bool {
		if members[i].IsSelf != members[j].IsSelf {
			return members[i].IsSelf
		}
		return false
	})

	activeNum := p.activeNum
	if p.inChannel && activeNum < len(members) {
		activeNum = len(members)
	}

	st := OopzState{
		Connected:        p.connected,
		MicEnabled:       p.micEnabled,
		HeadphoneEnabled: p.headphoneEnabled,
		MicForbidden:     p.micForbidden,
		Talking:          p.talking,
		InChannel:        p.inChannel,
		AreaID:           p.areaID,
		ChannelID:        p.channelID,
		ActiveNum:        activeNum,
		Members:          members,
		UpdatedAt:        time.Now().UnixMilli(),
	}
	p.mu.Unlock()

	// Convert any local Windows avatar cache paths into inline data URIs outside p.mu.
	for i := range st.Members {
		if st.Members[i].Avatar != "" {
			st.Members[i].Avatar = p.resolveAvatar(st.Members[i].Avatar)
		}
	}

	sigBytes, _ := json.Marshal(struct {
		C  bool
		M  bool
		H  bool
		F  bool
		T  bool
		In bool
		A  string
		Ch string
		N  int
		Mb []OopzMember
	}{st.Connected, st.MicEnabled, st.HeadphoneEnabled, st.MicForbidden, st.Talking, st.InChannel, st.AreaID, st.ChannelID, st.ActiveNum, st.Members})
	sig := string(sigBytes)

	p.mu.Lock()
	if !force && sig == p.lastPub {
		p.mu.Unlock()
		return
	}
	p.lastPub = sig
	p.mu.Unlock()

	p.pctx.PublishState(st)
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
