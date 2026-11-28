package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
)

type LyricLine struct {
	TimeSec float64 `json:"timeSec"`
	Text    string  `json:"text"`
	Trans   string  `json:"trans,omitempty"`
}

type EnrichedMediaState struct {
	HasSession  bool        `json:"hasSession"`
	SongID      string      `json:"songId,omitempty"`
	Source      string      `json:"source,omitempty"`
	Title       string      `json:"title"`
	Artist      string      `json:"artist"`
	Album       string      `json:"album"`
	AppID       string      `json:"appId"`
	Status      string      `json:"status"`
	PositionSec  float64     `json:"positionSec"`
	DurationSec  float64     `json:"durationSec"`
	PlaybackRate float64     `json:"playbackRate,omitempty"`
	Thumbnail    string      `json:"thumbnail,omitempty"`
	UpdatedAt   int64       `json:"updatedAt"`
	Lyrics      []LyricLine `json:"lyrics,omitempty"`
	PlainLyrics string      `json:"plainLyrics,omitempty"`
	LyricStatus string      `json:"lyricStatus,omitempty"` // "", "loading", "synced", "plain", "none"
}

type lyricEntry struct {
	synced []LyricLine
	plain  string
	status string
}

const maxLyricCacheEntries = 200

type mediaServerPlugin struct {
	srvCtx plugin.ServerContext

	mu         sync.RWMutex
	cache      map[string]lyricEntry
	cacheOrder []string
	inflight   map[string]bool
	client     *http.Client
}

func init() {
	plugin.RegisterServer(&mediaServerPlugin{
		cache:    make(map[string]lyricEntry),
		inflight: make(map[string]bool),
		client:   &http.Client{Timeout: 4 * time.Second},
	})
}

func (p *mediaServerPlugin) ID() string { return "media-smtc" }

func (p *mediaServerPlugin) Start(ctx context.Context, srv plugin.ServerContext) error {
	p.srvCtx = srv
	<-ctx.Done()
	return ctx.Err()
}

func (p *mediaServerPlugin) OnPCState(_ context.Context, raw json.RawMessage) (any, bool) {
	var st EnrichedMediaState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, false
	}
	if !st.HasSession || strings.TrimSpace(st.Title) == "" {
		return st, true
	}

	key := trackKey(st.SongID, st.Artist, st.Title)
	p.mu.RLock()
	cached, ok := p.cache[key]
	loading := p.inflight[key]
	p.mu.RUnlock()

	if ok {
		st.Lyrics = cached.synced
		st.PlainLyrics = cached.plain
		st.LyricStatus = cached.status
		return st, true
	}

	st.LyricStatus = "loading"
	if !loading {
		p.mu.Lock()
		if !p.inflight[key] {
			p.inflight[key] = true
			go p.fetchLyricsAsync(key, st.SongID, st.Artist, st.Title)
		}
		p.mu.Unlock()
	}
	return st, true
}

func (p *mediaServerPlugin) HandleAction(_ context.Context, _ string, _ json.RawMessage) (bool, any, error) {
	// Forward all media control actions (play_pause, next, prev) to PC Agent.
	return false, nil, nil
}

func (p *mediaServerPlugin) fetchLyricsAsync(key, songID, artist, title string) {
	var entry lyricEntry
	if songID != "" {
		entry = p.queryNeteaseLyrics(songID)
	}
	if entry.status == "" || entry.status == "none" {
		entry = p.queryLRCLIB(artist, title)
	}

	p.mu.Lock()
	if _, exists := p.cache[key]; !exists {
		p.cacheOrder = append(p.cacheOrder, key)
	}
	p.cache[key] = entry
	for len(p.cacheOrder) > maxLyricCacheEntries {
		oldest := p.cacheOrder[0]
		p.cacheOrder = p.cacheOrder[1:]
		delete(p.cache, oldest)
	}
	delete(p.inflight, key)
	p.mu.Unlock()

	if p.srvCtx == nil {
		return
	}
	// Re-read latest state and attach newly fetched lyrics if still on the same track.
	raw, ok := p.srvCtx.GetState(p.ID())
	if !ok {
		return
	}
	var cur EnrichedMediaState
	if err := json.Unmarshal(raw, &cur); err != nil {
		return
	}
	if trackKey(cur.SongID, cur.Artist, cur.Title) != key {
		return
	}
	cur.Lyrics = entry.synced
	cur.PlainLyrics = entry.plain
	cur.LyricStatus = entry.status
	p.srvCtx.PublishState(cur)
}

func (p *mediaServerPlugin) queryNeteaseLyrics(songID string) lyricEntry {
	endpoint := "https://music.163.com/api/song/lyric?id=" + url.QueryEscape(songID) + "&lv=-1&tv=-1"
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return lyricEntry{status: "none"}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := p.client.Do(req)
	if err != nil {
		return lyricEntry{status: "none"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return lyricEntry{status: "none"}
	}

	var body struct {
		Lrc struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		Tlyric struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return lyricEntry{status: "none"}
	}
	synced := parseLRC(body.Lrc.Lyric)
	if len(synced) > 0 {
		if trans := parseLRC(body.Tlyric.Lyric); len(trans) > 0 {
			mergeTranslations(synced, trans)
		}
		return lyricEntry{synced: synced, status: "synced"}
	}
	return lyricEntry{status: "none"}
}

func mergeTranslations(orig, trans []LyricLine) {
	j := 0
	for i := range orig {
		for j < len(trans) && trans[j].TimeSec < orig[i].TimeSec-0.25 {
			j++
		}
		best := -1
		bestDiff := 0.35
		for k := j; k < len(trans) && trans[k].TimeSec <= orig[i].TimeSec+0.35; k++ {
			d := math.Abs(trans[k].TimeSec - orig[i].TimeSec)
			if d < bestDiff {
				bestDiff = d
				best = k
			}
		}
		if best >= 0 && trans[best].Text != orig[i].Text {
			orig[i].Trans = trans[best].Text
		}
	}
}

func (p *mediaServerPlugin) queryLRCLIB(artist, title string) lyricEntry {
	q := url.Values{}
	q.Set("track_name", title)
	if artist != "" {
		q.Set("artist_name", artist)
	}
	req, err := http.NewRequest(http.MethodGet, "https://lrclib.net/api/get?"+q.Encode(), nil)
	if err != nil {
		return lyricEntry{status: "none"}
	}
	req.Header.Set("User-Agent", "SideCenter/0.1")

	resp, err := p.client.Do(req)
	if err != nil {
		return lyricEntry{status: "none"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return lyricEntry{status: "none"}
	}

	var body struct {
		SyncedLyrics string `json:"syncedLyrics"`
		PlainLyrics  string `json:"plainLyrics"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return lyricEntry{status: "none"}
	}
	if synced := parseLRC(body.SyncedLyrics); len(synced) > 0 {
		return lyricEntry{synced: synced, plain: body.PlainLyrics, status: "synced"}
	}
	if strings.TrimSpace(body.PlainLyrics) != "" {
		return lyricEntry{plain: body.PlainLyrics, status: "plain"}
	}
	return lyricEntry{status: "none"}
}

var lrcTagRe = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)

func parseLRC(raw string) []LyricLine {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []LyricLine
	for _, line := range strings.Split(raw, "\n") {
		matches := lrcTagRe.FindAllStringSubmatch(line, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(lrcTagRe.ReplaceAllString(line, ""))
		if text == "" {
			continue
		}
		for _, m := range matches {
			min, _ := strconv.Atoi(m[1])
			sec, _ := strconv.Atoi(m[2])
			frac := 0.0
			if m[3] != "" {
				f, _ := strconv.Atoi(m[3])
				switch len(m[3]) {
				case 1:
					frac = float64(f) / 10.0
				case 2:
					frac = float64(f) / 100.0
				default:
					frac = float64(f) / 1000.0
				}
			}
			out = append(out, LyricLine{
				TimeSec: float64(min*60+sec) + frac,
				Text:    text,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].TimeSec < out[j].TimeSec
	})
	return out
}

func trackKey(songID, artist, title string) string {
	if songID != "" {
		return "ncm:" + songID
	}
	return strings.ToLower(strings.TrimSpace(artist) + "|" + strings.TrimSpace(title))
}
