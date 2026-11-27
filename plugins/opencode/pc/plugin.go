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
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
	"sidecenter/pkg/protocol"
)

const (
	maxTrackedSessions = 20
	maxPublishedTasks  = 12
	maxRecentOps       = 3
	maxLastTextRunes   = 280
	maxStreamBufBytes  = 2048
	deltaPublishGap    = 250 * time.Millisecond
	finishedSessionTTL = 60 * time.Second
)

// OpenCodeOp represents one recent tool/operation executed by OpenCode.
type OpenCodeOp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	Status  string `json:"status"` // "running" | "ok" | "error"
}

// OpenCodeTask represents one top-level OpenCode session tracked by SideCenter.
type OpenCodeTask struct {
	SessionID   string       `json:"sessionId"`
	Title       string       `json:"title"`
	Directory   string       `json:"directory"`
	ProjectName string       `json:"projectName"`
	Status      string       `json:"status"` // "running" | "waiting" | "done" | "error" | "interrupted"
	Detail      string       `json:"detail,omitempty"`
	LastText    string       `json:"lastText,omitempty"`
	RecentOps   []OpenCodeOp `json:"recentOps,omitempty"`
	StartedAt   int64        `json:"startedAt,omitempty"`
	UpdatedAt   int64        `json:"updatedAt"`
}

// OpenCodeState is published to Hub & Web Displays.
type OpenCodeState struct {
	Connected    bool           `json:"connected"`
	RunningCount int            `json:"runningCount"`
	WaitingCount int            `json:"waitingCount"`
	Tasks        []OpenCodeTask `json:"tasks"`
	UpdatedAt    int64          `json:"updatedAt"`
}

type ocServiceInfo struct {
	URL      string `json:"url"`
	PID      int    `json:"pid"`
	Password string `json:"password"`
}

type ocSession struct {
	SessionID  string
	ParentID   string
	Title      string
	Directory  string
	Status     string // "running" | "waiting" | "done" | "error" | "interrupted"
	Detail     string
	LastText   string
	StreamKey  string
	StreamBuf  string
	RecentOps  []OpenCodeOp
	StartedAt  int64
	UpdatedAt  int64
	WasRunning bool
	MetaLoaded bool
}

type openCodePlugin struct {
	mu           sync.Mutex
	pctx         plugin.PCContext
	sessions     map[string]*ocSession
	connected    bool
	lastPub      string
	lastDeltaPub time.Time
	httpCli      *http.Client
}

func init() {
	plugin.RegisterPC(&openCodePlugin{
		sessions: make(map[string]*ocSession),
		httpCli:  &http.Client{Timeout: 5 * time.Second},
	})
}

func (p *openCodePlugin) ID() string { return "opencode" }

func (p *openCodePlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	p.pctx = pctx
	if runtime.GOOS != "windows" {
		<-ctx.Done()
		return ctx.Err()
	}

	// Gate both SSE subscription and expiry checks on WaitDisplays so PC uses ~0% CPU
	// and opens 0 sockets/timers whenever no Web Display is active.
	for {
		if !pctx.WaitDisplays(ctx) {
			return ctx.Err()
		}

		sessCtx, cancelSess := context.WithCancel(ctx)
		sseDone := make(chan struct{})
		go func() {
			defer close(sseDone)
			for sessCtx.Err() == nil {
				svc, err := loadOpenCodeService()
				if err != nil {
					p.setConnected(false)
					select {
					case <-time.After(5 * time.Second):
						continue
					case <-sessCtx.Done():
						return
					}
				}

				if err := p.streamEvents(sessCtx, svc); err != nil && !errors.Is(err, context.Canceled) {
					p.setConnected(false)
				}
				select {
				case <-time.After(3 * time.Second):
				case <-sessCtx.Done():
					return
				}
			}
		}()

		p.expireFinished()
		p.publishState(true)

		ticker := time.NewTicker(1 * time.Second)
		for pctx.HasDisplays() {
			select {
			case <-ticker.C:
				p.expireFinished()
			case <-ctx.Done():
				ticker.Stop()
				cancelSess()
				<-sseDone
				return ctx.Err()
			}
		}
		ticker.Stop()

		cancelSess()
		<-sseDone
		p.setConnected(false)
	}
}

func (p *openCodePlugin) HandleAction(ctx context.Context, action string, payload json.RawMessage) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("opencode plugin is only supported on Windows")
	}

	switch action {
	case "open":
		var req struct {
			SessionID string `json:"sessionId"`
			Directory string `json:"directory"`
			Title     string `json:"title"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid open payload: %w", err)
		}
		if req.SessionID != "" {
			p.mu.Lock()
			if s, ok := p.sessions[req.SessionID]; ok {
				if req.Directory == "" {
					req.Directory = s.Directory
				}
				if req.Title == "" {
					req.Title = s.Title
				}
			}
			p.mu.Unlock()
		}
		method, err := focusOrLaunchSession(req.SessionID, req.Title, req.Directory)
		if err != nil {
			return nil, err
		}
		// Once the user opens/views a finished session, remove it from the Web list.
		if req.SessionID != "" {
			p.removeIfFinished(req.SessionID)
		}
		return map[string]any{"ok": true, "method": method}, nil

	default:
		return nil, fmt.Errorf("unsupported opencode action: %s", action)
	}
}

func (p *openCodePlugin) setConnected(v bool) {
	p.mu.Lock()
	changed := p.connected != v
	p.connected = v
	p.mu.Unlock()
	if changed {
		p.publishState(false)
	}
}

func loadOpenCodeService() (*ocServiceInfo, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	stateDir := os.Getenv("XDG_STATE_HOME")
	if stateDir == "" {
		stateDir = filepath.Join(home, ".local", "state")
	}
	b, err := os.ReadFile(filepath.Join(stateDir, "opencode", "service.json"))
	if err != nil {
		return nil, err
	}
	var svc ocServiceInfo
	if err := json.Unmarshal(b, &svc); err != nil {
		return nil, err
	}
	svc.URL = strings.TrimRight(strings.TrimSpace(svc.URL), "/")
	if svc.URL == "" {
		return nil, errors.New("empty service url")
	}
	return &svc, nil
}

func authHeader(svc *ocServiceInfo) string {
	if svc.Password == "" {
		return ""
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+svc.Password))
}

func (p *openCodePlugin) streamEvents(ctx context.Context, svc *ocServiceInfo) error {
	types := []string{
		"session.status",
		"session.execution.started",
		"session.execution.succeeded",
		"session.execution.failed",
		"session.execution.interrupted",
		"session.created",
		"session.renamed",
		"session.viewed",
		"session.text.started",
		"session.text.delta",
		"session.text.ended",
		"session.tool.input.started",
		"session.tool.called",
		"session.tool.success",
		"session.tool.failed",
		"permission.asked",
		"permission.replied",
		"form.created",
		"form.replied",
		"form.cancelled",
	}
	q := url.Values{}
	for _, t := range types {
		q.Add("types", t)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, svc.URL+"/api/event?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if ah := authHeader(svc); ah != "" {
		req.Header.Set("Authorization", ah)
	}

	// Dedicated client without Timeout for long-lived SSE stream.
	sseCli := &http.Client{}
	resp, err := sseCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("opencode sse status %d", resp.StatusCode)
	}

	p.setConnected(true)
	p.pctx.Logf("connected to OpenCode service SSE: %s", svc.URL)

	// Sync currently active sessions right after connecting.
	go p.syncActiveSessions(ctx, svc)

	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	var dataBuf strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if dataBuf.Len() > 0 {
				p.handleSSEFrame(ctx, svc, dataBuf.String())
				dataBuf.Reset()
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			chunk := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(chunk)
		}
	}
}

func (p *openCodePlugin) syncActiveSessions(ctx context.Context, svc *ocServiceInfo) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, svc.URL+"/api/session/active", nil)
	if err != nil {
		return
	}
	if ah := authHeader(svc); ah != "" {
		req.Header.Set("Authorization", ah)
	}
	resp, err := p.httpCli.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var body struct {
		Data map[string]struct {
			Type string `json:"type"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return
	}

	now := time.Now().UnixMilli()
	var needMeta []string
	p.mu.Lock()
	for sid := range body.Data {
		s := p.getOrCreateLocked(sid, "", now)
		s.Status = "running"
		s.WasRunning = true
		if s.StartedAt == 0 {
			s.StartedAt = now
		}
		s.UpdatedAt = now
		if !s.MetaLoaded {
			needMeta = append(needMeta, sid)
		}
	}
	p.pruneLocked()
	p.mu.Unlock()

	for _, sid := range needMeta {
		p.fetchSessionMeta(ctx, svc, sid)
	}
	p.publishState(false)
}

func (p *openCodePlugin) fetchSessionMeta(ctx context.Context, svc *ocServiceInfo, sessionID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, svc.URL+"/api/session/"+url.PathEscape(sessionID), nil)
	if err != nil {
		return
	}
	if ah := authHeader(svc); ah != "" {
		req.Header.Set("Authorization", ah)
	}
	resp, err := p.httpCli.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var body struct {
		Data struct {
			ID       string `json:"id"`
			ParentID string `json:"parentID"`
			Title    string `json:"title"`
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return
	}

	p.mu.Lock()
	if s, ok := p.sessions[sessionID]; ok {
		s.ParentID = body.Data.ParentID
		if body.Data.Title != "" {
			s.Title = body.Data.Title
		}
		if body.Data.Location.Directory != "" {
			s.Directory = body.Data.Location.Directory
		}
		s.MetaLoaded = true
	}
	p.mu.Unlock()
	p.publishState(false)
}

func (p *openCodePlugin) handleSSEFrame(ctx context.Context, svc *ocServiceInfo, raw string) {
	var env struct {
		Type     string `json:"type"`
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return
	}

	now := time.Now().UnixMilli()
	dir := env.Location.Directory

	switch env.Type {
	case "session.execution.started":
		var d struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.onSessionRunning(ctx, svc, d.SessionID, dir, now)

	case "session.status":
		var d struct {
			SessionID string `json:"sessionID"`
			Status    struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"status"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		switch d.Status.Type {
		case "busy", "retry":
			p.onSessionRunning(ctx, svc, d.SessionID, dir, now)
		case "idle":
			p.onSessionFinished(ctx, svc, d.SessionID, dir, "done", "", now)
		}

	case "session.execution.succeeded":
		var d struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.onSessionFinished(ctx, svc, d.SessionID, dir, "done", "", now)

	case "session.execution.failed":
		var d struct {
			SessionID string `json:"sessionID"`
			Error     struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.onSessionFinished(ctx, svc, d.SessionID, dir, "error", d.Error.Message, now)

	case "session.execution.interrupted":
		var d struct {
			SessionID string `json:"sessionID"`
			Reason    string `json:"reason"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.mu.Lock()
		if s, ok := p.sessions[d.SessionID]; ok {
			s.Status = "interrupted"
			s.WasRunning = false
			s.RecentOps = nil
			s.Detail = d.Reason
			s.UpdatedAt = now
		}
		p.mu.Unlock()
		p.publishState(false)

	case "session.viewed":
		var d struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.removeIfFinished(d.SessionID)

	case "session.created", "session.renamed":
		var d struct {
			SessionID string `json:"sessionID"`
			ID        string `json:"id"`
			ParentID  string `json:"parentID"`
			Title     string `json:"title"`
		}
		if json.Unmarshal(env.Data, &d) != nil {
			return
		}
		sid := d.SessionID
		if sid == "" {
			sid = d.ID
		}
		if sid == "" {
			return
		}
		p.mu.Lock()
		if s, ok := p.sessions[sid]; ok {
			if d.Title != "" {
				s.Title = d.Title
			}
			if d.ParentID != "" {
				s.ParentID = d.ParentID
			}
			if dir != "" && s.Directory == "" {
				s.Directory = dir
			}
			s.UpdatedAt = now
		}
		p.mu.Unlock()
		p.publishState(false)

	case "permission.asked":
		var d struct {
			SessionID string `json:"sessionID"`
			Action    string `json:"action"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.onSessionWaiting(ctx, svc, d.SessionID, dir, "Permission: "+d.Action, now)

	case "form.created":
		var d struct {
			Form struct {
				SessionID string `json:"sessionID"`
				Title     string `json:"title"`
			} `json:"form"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.Form.SessionID == "" {
			return
		}
		detail := "Waiting for input"
		if d.Form.Title != "" {
			detail = d.Form.Title
		}
		p.onSessionWaiting(ctx, svc, d.Form.SessionID, dir, detail, now)

	case "permission.replied", "form.replied", "form.cancelled":
		var d struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.mu.Lock()
		if s, ok := p.sessions[d.SessionID]; ok && s.Status == "waiting" {
			s.Status = "running"
			s.Detail = ""
			s.UpdatedAt = now
		}
		p.mu.Unlock()
		p.publishState(false)

	case "session.text.started":
		var d struct {
			SessionID          string `json:"sessionID"`
			AssistantMessageID string `json:"assistantMessageID"`
			Ordinal            int    `json:"ordinal"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		p.mu.Lock()
		s := p.getOrCreateLocked(d.SessionID, dir, now)
		s.StreamKey = d.AssistantMessageID + ":" + strconv.Itoa(d.Ordinal)
		s.StreamBuf = ""
		p.mu.Unlock()

	case "session.text.delta":
		var d struct {
			SessionID          string `json:"sessionID"`
			AssistantMessageID string `json:"assistantMessageID"`
			Ordinal            int    `json:"ordinal"`
			Delta              string `json:"delta"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" || d.Delta == "" {
			return
		}
		key := d.AssistantMessageID + ":" + strconv.Itoa(d.Ordinal)
		shouldPublish := false
		p.mu.Lock()
		s := p.getOrCreateLocked(d.SessionID, dir, now)
		if s.StreamKey != key {
			s.StreamKey = key
			s.StreamBuf = ""
		}
		if len(s.StreamBuf) < maxStreamBufBytes {
			rem := maxStreamBufBytes - len(s.StreamBuf)
			if len(d.Delta) > rem {
				s.StreamBuf += d.Delta[:rem]
			} else {
				s.StreamBuf += d.Delta
			}
		}
		if txt := cleanSnippet(s.StreamBuf, maxLastTextRunes); txt != "" {
			s.LastText = txt
			s.UpdatedAt = now
			if time.Since(p.lastDeltaPub) >= deltaPublishGap {
				p.lastDeltaPub = time.Now()
				shouldPublish = true
			}
		}
		p.mu.Unlock()
		if shouldPublish {
			p.publishState(false)
		}

	case "session.text.ended":
		var d struct {
			SessionID          string `json:"sessionID"`
			AssistantMessageID string `json:"assistantMessageID"`
			Ordinal            int    `json:"ordinal"`
			Text               string `json:"text"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" {
			return
		}
		txt := cleanSnippet(d.Text, maxLastTextRunes)
		if txt == "" {
			return
		}
		p.mu.Lock()
		s := p.getOrCreateLocked(d.SessionID, dir, now)
		s.LastText = txt
		s.StreamBuf = ""
		s.UpdatedAt = now
		p.mu.Unlock()
		p.publishState(false)

	case "session.tool.input.started":
		var d struct {
			SessionID string `json:"sessionID"`
			ID        string `json:"id"`
			Name      string `json:"name"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" || d.ID == "" {
			return
		}
		p.mu.Lock()
		s := p.getOrCreateLocked(d.SessionID, dir, now)
		upsertRecentOp(s, OpenCodeOp{
			ID:     d.ID,
			Name:   formatToolName(d.Name),
			Status: "running",
		})
		s.UpdatedAt = now
		p.mu.Unlock()
		p.publishState(false)

	case "session.tool.called":
		var d struct {
			SessionID string         `json:"sessionID"`
			ID        string         `json:"id"`
			Input     map[string]any `json:"input"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" || d.ID == "" {
			return
		}
		summary := summarizeToolInput(d.Input)
		p.mu.Lock()
		s := p.getOrCreateLocked(d.SessionID, dir, now)
		updated := false
		for i := range s.RecentOps {
			if s.RecentOps[i].ID == d.ID {
				if summary != "" {
					s.RecentOps[i].Summary = summary
				}
				updated = true
				break
			}
		}
		if !updated {
			upsertRecentOp(s, OpenCodeOp{
				ID:      d.ID,
				Name:    "TOOL",
				Summary: summary,
				Status:  "running",
			})
		}
		s.UpdatedAt = now
		p.mu.Unlock()
		p.publishState(false)

	case "session.tool.success", "session.tool.failed":
		var d struct {
			SessionID string `json:"sessionID"`
			ID        string `json:"id"`
		}
		if json.Unmarshal(env.Data, &d) != nil || d.SessionID == "" || d.ID == "" {
			return
		}
		st := "ok"
		if env.Type == "session.tool.failed" {
			st = "error"
		}
		p.mu.Lock()
		if s, ok := p.sessions[d.SessionID]; ok {
			for i := range s.RecentOps {
				if s.RecentOps[i].ID == d.ID {
					s.RecentOps[i].Status = st
					break
				}
			}
			s.UpdatedAt = now
		}
		p.mu.Unlock()
		p.publishState(false)
	}
}

func (p *openCodePlugin) onSessionRunning(ctx context.Context, svc *ocServiceInfo, sid, dir string, now int64) {
	p.mu.Lock()
	s := p.getOrCreateLocked(sid, dir, now)
	s.Status = "running"
	s.Detail = ""
	if !s.WasRunning {
		s.StartedAt = now
	}
	s.WasRunning = true
	s.UpdatedAt = now
	needMeta := !s.MetaLoaded
	p.pruneLocked()
	p.mu.Unlock()

	if needMeta {
		go p.fetchSessionMeta(ctx, svc, sid)
	}
	p.publishState(false)
}

func (p *openCodePlugin) onSessionWaiting(ctx context.Context, svc *ocServiceInfo, sid, dir, detail string, now int64) {
	p.mu.Lock()
	s := p.getOrCreateLocked(sid, dir, now)
	s.Status = "waiting"
	s.Detail = detail
	s.UpdatedAt = now
	needMeta := !s.MetaLoaded
	parentID := s.ParentID
	title := s.Title
	sessDir := s.Directory
	p.mu.Unlock()

	if needMeta {
		p.fetchSessionMeta(ctx, svc, sid)
		p.mu.Lock()
		if s2, ok := p.sessions[sid]; ok {
			parentID = s2.ParentID
			title = s2.Title
			sessDir = s2.Directory
		}
		p.mu.Unlock()
	}
	p.publishState(false)

	if parentID != "" {
		return
	}
	if isOpenCodeFocused(sid, title, sessDir) {
		return
	}
	p.pctx.PushNotify(protocol.Notification{
		ID:         "oc-wait-" + sid,
		Plugin:     p.ID(),
		Source:     "OPENCODE // " + projectBaseName(sessDir),
		Title:      nonEmpty(title, "OpenCode 需要确认"),
		Body:       detail,
		Level:      "warn",
		DurationMs: 12000,
		Click: &protocol.NotifyAction{
			Plugin:  p.ID(),
			Action:  "open",
			Payload: protocol.MustMarshal(map[string]string{"sessionId": sid, "directory": sessDir}),
		},
		Timestamp: now,
	})
}

func (p *openCodePlugin) onSessionFinished(ctx context.Context, svc *ocServiceInfo, sid, dir, outcome, detail string, now int64) {
	p.mu.Lock()
	s := p.getOrCreateLocked(sid, dir, now)
	wasRunning := s.WasRunning
	s.Status = outcome
	s.Detail = detail
	s.WasRunning = false
	s.RecentOps = nil
	s.UpdatedAt = now
	needMeta := !s.MetaLoaded
	parentID := s.ParentID
	title := s.Title
	sessDir := s.Directory
	p.pruneLocked()
	p.mu.Unlock()

	// Avoid duplicate completion alerts when both session.execution.succeeded and session.status(idle) fire.
	if !wasRunning {
		p.publishState(false)
		return
	}

	if needMeta {
		p.fetchSessionMeta(ctx, svc, sid)
		p.mu.Lock()
		if s2, ok := p.sessions[sid]; ok {
			parentID = s2.ParentID
			title = s2.Title
			sessDir = s2.Directory
		}
		p.mu.Unlock()
	}

	p.publishState(false)

	// Skip subagent/child sessions so background explore/general subagents don't steal focus.
	if parentID != "" {
		return
	}

	// If OpenCode terminal/desktop is already in focus on PC, the user has already seen it:
	// remove it from the display list and do not push a popup.
	if isOpenCodeFocused(sid, title, sessDir) {
		p.removeIfFinished(sid)
		return
	}

	level := "ok"
	body := projectBaseName(sessDir) + " · 任务已完成"
	if outcome == "error" {
		level = "danger"
		body = nonEmpty(detail, projectBaseName(sessDir)+" · 任务执行失败")
	}

	p.pctx.PushNotify(protocol.Notification{
		ID:         "oc-done-" + sid,
		Plugin:     p.ID(),
		Source:     "OPENCODE // " + projectBaseName(sessDir),
		Title:      nonEmpty(title, "OpenCode 任务完成"),
		Body:       body,
		Level:      level,
		DurationMs: 10000,
		Click: &protocol.NotifyAction{
			Plugin:  p.ID(),
			Action:  "open",
			Payload: protocol.MustMarshal(map[string]string{"sessionId": sid, "directory": sessDir}),
		},
		Timestamp: now,
	})
}

func (p *openCodePlugin) getOrCreateLocked(sid, dir string, now int64) *ocSession {
	s, ok := p.sessions[sid]
	if !ok {
		s = &ocSession{
			SessionID: sid,
			Directory: dir,
			Status:    "running",
			UpdatedAt: now,
		}
		p.sessions[sid] = s
	} else if dir != "" && s.Directory == "" {
		s.Directory = dir
	}
	return s
}

func (p *openCodePlugin) removeIfFinished(sid string) {
	removed := false
	p.mu.Lock()
	if s, ok := p.sessions[sid]; ok && s.Status != "running" && s.Status != "waiting" {
		delete(p.sessions, sid)
		removed = true
	}
	p.mu.Unlock()
	if removed {
		if p.pctx != nil {
			p.pctx.DismissNotify("oc-done-" + sid)
		}
		p.publishState(false)
	}
}

func (p *openCodePlugin) expireFinished() {
	cutoff := time.Now().Add(-finishedSessionTTL).UnixMilli()
	var expired []string
	p.mu.Lock()
	for id, s := range p.sessions {
		if s.Status != "running" && s.Status != "waiting" && s.UpdatedAt > 0 && s.UpdatedAt <= cutoff {
			delete(p.sessions, id)
			expired = append(expired, id)
		}
	}
	p.mu.Unlock()
	if len(expired) > 0 {
		if p.pctx != nil {
			for _, id := range expired {
				p.pctx.DismissNotify("oc-done-" + id)
			}
		}
		p.publishState(false)
	}
}

func (p *openCodePlugin) pruneLocked() {
	if len(p.sessions) <= maxTrackedSessions {
		return
	}
	type item struct {
		id  string
		upd int64
	}
	var finished []item
	for id, s := range p.sessions {
		if s.Status != "running" && s.Status != "waiting" {
			finished = append(finished, item{id: id, upd: s.UpdatedAt})
		}
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].upd < finished[j].upd })
	for _, it := range finished {
		if len(p.sessions) <= maxTrackedSessions {
			break
		}
		delete(p.sessions, it.id)
	}
}

func (p *openCodePlugin) publishState(force bool) {
	if p.pctx == nil {
		return
	}
	if !force && !p.pctx.HasDisplays() {
		return
	}

	p.mu.Lock()
	var tasks []OpenCodeTask
	running := 0
	waiting := 0
	for _, s := range p.sessions {
		if s.ParentID != "" {
			continue
		}
		if s.Status == "running" {
			running++
		} else if s.Status == "waiting" {
			waiting++
		}
		var ops []OpenCodeOp
		if len(s.RecentOps) > 0 {
			ops = make([]OpenCodeOp, len(s.RecentOps))
			copy(ops, s.RecentOps)
		}
		tasks = append(tasks, OpenCodeTask{
			SessionID:   s.SessionID,
			Title:       nonEmpty(s.Title, s.SessionID),
			Directory:   s.Directory,
			ProjectName: projectBaseName(s.Directory),
			Status:      s.Status,
			Detail:      s.Detail,
			LastText:    s.LastText,
			RecentOps:   ops,
			StartedAt:   s.StartedAt,
			UpdatedAt:   s.UpdatedAt,
		})
	}
	connected := p.connected
	p.mu.Unlock()

	sort.Slice(tasks, func(i, j int) bool {
		pi, pj := statusPriority(tasks[i].Status), statusPriority(tasks[j].Status)
		if pi != pj {
			return pi < pj
		}
		return tasks[i].UpdatedAt > tasks[j].UpdatedAt
	})
	if len(tasks) > maxPublishedTasks {
		tasks = tasks[:maxPublishedTasks]
	}

	st := OpenCodeState{
		Connected:    connected,
		RunningCount: running,
		WaitingCount: waiting,
		Tasks:        tasks,
		UpdatedAt:    time.Now().UnixMilli(),
	}

	// Deduplicate unchanged payloads.
	sigBytes, _ := json.Marshal(struct {
		C bool
		R int
		W int
		T []OpenCodeTask
	}{st.Connected, st.RunningCount, st.WaitingCount, st.Tasks})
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

func statusPriority(st string) int {
	switch st {
	case "waiting":
		return 0
	case "running":
		return 1
	case "error":
		return 2
	case "done":
		return 3
	default:
		return 4
	}
}

func projectBaseName(dir string) string {
	d := strings.TrimRight(strings.TrimSpace(dir), `\/`)
	if d == "" {
		return "OPENCODE"
	}
	return strings.ToUpper(filepath.Base(d))
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

func upsertRecentOp(s *ocSession, op OpenCodeOp) {
	for i := range s.RecentOps {
		if s.RecentOps[i].ID == op.ID {
			if op.Name != "" {
				s.RecentOps[i].Name = op.Name
			}
			if op.Summary != "" {
				s.RecentOps[i].Summary = op.Summary
			}
			if op.Status != "" {
				s.RecentOps[i].Status = op.Status
			}
			return
		}
	}
	s.RecentOps = append([]OpenCodeOp{op}, s.RecentOps...)
	if len(s.RecentOps) > maxRecentOps {
		s.RecentOps = s.RecentOps[:maxRecentOps]
	}
}

func formatToolName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "TOOL"
	}
	if idx := strings.LastIndexAny(s, ".:/"); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	return strings.ToUpper(s)
}

func summarizeToolInput(input map[string]any) string {
	if len(input) == 0 {
		return ""
	}
	keys := []string{
		"description",
		"command",
		"filePath",
		"file_path",
		"path",
		"pattern",
		"query",
		"url",
		"prompt",
		"title",
	}
	for _, k := range keys {
		if v, ok := input[k]; ok {
			if str, ok := v.(string); ok {
				if clean := cleanSnippet(str, 72); clean != "" {
					return clean
				}
			}
		}
	}
	return ""
}

func cleanSnippet(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Collapse excessive blank lines while keeping readable line breaks for AI output.
	lines := strings.Split(trimmed, "\n")
	var out []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			out = append(out, ln)
		}
	}
	joined := strings.Join(out, "\n")
	runes := []rune(joined)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return joined
}
