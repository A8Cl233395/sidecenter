//go:build windows

package pc

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modWinSQLite3     = windows.NewLazySystemDLL("winsqlite3.dll")
	procSQLiteOpenV2  = modWinSQLite3.NewProc("sqlite3_open_v2")
	procSQLiteCloseV2 = modWinSQLite3.NewProc("sqlite3_close_v2")
	procSQLitePrepV2  = modWinSQLite3.NewProc("sqlite3_prepare_v2")
	procSQLiteStep    = modWinSQLite3.NewProc("sqlite3_step")
	procSQLiteColText = modWinSQLite3.NewProc("sqlite3_column_text")
	procSQLiteColInt64 = modWinSQLite3.NewProc("sqlite3_column_int64")
	procSQLiteFinal   = modWinSQLite3.NewProc("sqlite3_finalize")
)

const (
	sqliteOK           = 0
	sqliteRow          = 100
	sqliteOpenReadOnly = 0x00000001
	sqliteOpenURI      = 0x00000040
)

type neteaseTrack struct {
	SongID      string
	Title       string
	Artist      string
	Album       string
	CoverURL    string
	DurationSec float64
	PlaytimeMs  int64
}

type ncmHistoryJSON struct {
	ID       json.RawMessage `json:"id"`
	Name     string          `json:"name"`
	Duration float64         `json:"duration"`
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
}

func isNeteaseApp(appID string) bool {
	l := strings.ToLower(appID)
	return strings.Contains(l, "cloudmusic") || strings.Contains(l, "netease")
}

// lookupNeteaseTrack queries NetEase Cloud Music 3.x's local SQLite webdb.dat (read-only)
// using Windows' built-in winsqlite3.dll (zero CGO, zero external dependencies).
func lookupNeteaseTrack(matchTitle string) (*neteaseTrack, bool) {
	localApp := os.Getenv("LOCALAPPDATA")
	if localApp == "" {
		return nil, false
	}
	dbPath := filepath.Join(localApp, "Netease", "CloudMusic", "Library", "webdb.dat")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, false
	}
	if err := modWinSQLite3.Load(); err != nil {
		return nil, false
	}

	// Build SQLite read-only immutable URI so we never block or lock NetEase.
	slashPath := filepath.ToSlash(dbPath)
	uri := "file:/" + url.PathEscape(slashPath)
	uri = strings.ReplaceAll(uri, "%2F", "/")
	uri = strings.ReplaceAll(uri, "%3A", ":")
	uri += "?mode=ro&immutable=1"

	uriC := cStr(uri)
	var db uintptr
	r, _, _ := procSQLiteOpenV2.Call(
		uintptr(unsafe.Pointer(&uriC[0])),
		uintptr(unsafe.Pointer(&db)),
		sqliteOpenReadOnly|sqliteOpenURI,
		0,
	)
	if r != sqliteOK || db == 0 {
		if db != 0 {
			procSQLiteCloseV2.Call(db)
		}
		return nil, false
	}
	defer procSQLiteCloseV2.Call(db)

	sqlStr := cStr("SELECT id, playtime, jsonStr FROM historyTracks ORDER BY playtime DESC LIMIT 8")
	var stmt uintptr
	r, _, _ = procSQLitePrepV2.Call(
		db,
		uintptr(unsafe.Pointer(&sqlStr[0])),
		uintptr(len(sqlStr)-1),
		uintptr(unsafe.Pointer(&stmt)),
		0,
	)
	if r != sqliteOK || stmt == 0 {
		return nil, false
	}
	defer procSQLiteFinal.Call(stmt)

	normTarget := strings.ToLower(strings.TrimSpace(matchTitle))
	var first *neteaseTrack

	for {
		step, _, _ := procSQLiteStep.Call(stmt)
		if step != sqliteRow {
			break
		}
		idPtr, _, _ := procSQLiteColText.Call(stmt, 0)
		playtime, _, _ := procSQLiteColInt64.Call(stmt, 1)
		jsonPtr, _, _ := procSQLiteColText.Call(stmt, 2)

		idStr := goStrFromPtr(idPtr)
		rawJSON := goStrFromPtr(jsonPtr)
		if rawJSON == "" {
			continue
		}

		var item ncmHistoryJSON
		if err := json.Unmarshal([]byte(rawJSON), &item); err != nil {
			continue
		}

		var artists []string
		for _, a := range item.Artists {
			if a.Name != "" {
				artists = append(artists, a.Name)
			}
		}

		cover := strings.TrimSpace(item.Album.PicURL)
		if strings.HasPrefix(cover, "http://") {
			cover = "https://" + strings.TrimPrefix(cover, "http://")
		}
		if cover != "" && !strings.Contains(cover, "?param=") {
			cover += "?param=300y300"
		}

		t := &neteaseTrack{
			SongID:      strings.Trim(idStr, "\""),
			Title:       item.Name,
			Artist:      strings.Join(artists, " / "),
			Album:       item.Album.Name,
			CoverURL:    cover,
			DurationSec: item.Duration / 1000.0,
			PlaytimeMs:  int64(playtime),
		}
		if first == nil {
			first = t
		}
		if normTarget != "" && strings.ToLower(strings.TrimSpace(t.Title)) == normTarget {
			return t, true
		}
	}

	if first != nil && normTarget == "" {
		return first, true
	}
	return nil, false
}

func cStr(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

func goStrFromPtr(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	// Find null terminator safely up to 256KB
	const maxLen = 256 * 1024
	raw := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), maxLen)
	for i, c := range raw {
		if c == 0 {
			return string(raw[:i])
		}
	}
	return ""
}
