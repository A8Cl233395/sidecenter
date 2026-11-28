package server

import (
	"math"
	"testing"
)

func TestParseLRCColonAndDotFractions(t *testing.T) {
	rawLrc := `[00:00.00] 作词 : nogami
[00:00.75] 作曲 : nogami
[00:01:51]Goodbye days all my pain
[00:04:74]Every day we start again
[00:32:52]Nah-nah-nah
[01:00:99]自分次第でどこまでも行けるのさ
`
	rawTrans := `[by:动漫音乐娘]
[00:01:51]告别往日 我所有伤痛
[00:04:74]每一天 我们都重新启程
[00:32:52]
[01:00:99]只要遵从本心 便能去往任何远方
`

	synced := parseLRC(rawLrc)
	if len(synced) != 6 {
		t.Fatalf("expected 6 lyric lines, got %d", len(synced))
	}

	trans := parseLRC(rawTrans)
	if len(trans) != 3 {
		t.Fatalf("expected 3 non-empty trans lines, got %d", len(trans))
	}

	mergeTranslations(synced, trans)

	wantTimes := []float64{0.0, 0.75, 1.51, 4.74, 32.52, 60.99}
	wantTrans := []string{"", "", "告别往日 我所有伤痛", "每一天 我们都重新启程", "", "只要遵从本心 便能去往任何远方"}
	for i := range synced {
		if math.Abs(synced[i].TimeSec-wantTimes[i]) > 1e-6 {
			t.Errorf("line %d: timeSec = %v, want %v", i, synced[i].TimeSec, wantTimes[i])
		}
		if synced[i].Trans != wantTrans[i] {
			t.Errorf("line %d: trans = %q, want %q", i, synced[i].Trans, wantTrans[i])
		}
	}
}
