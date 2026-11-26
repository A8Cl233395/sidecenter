//go:build !windows

package pc

type neteaseTrack struct {
	SongID      string
	Title       string
	Artist      string
	Album       string
	CoverURL    string
	DurationSec float64
	PlaytimeMs  int64
}

func isNeteaseApp(_ string) bool { return false }

func lookupNeteaseTrack(_ string) (*neteaseTrack, bool) { return nil, false }
