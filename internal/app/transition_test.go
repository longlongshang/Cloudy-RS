package app

import (
	"encoding/json"
	"testing"
	"time"
)

// What 淡入淡出 was set to before 歌曲过渡 stays as it was.
func TestTransitionSettings(t *testing.T) {
	var s settings
	if err := json.Unmarshal([]byte(`{"crossfade":true,"crossfadeSec":5}`), &s); err != nil {
		t.Fatal(err)
	}
	a := &app{settings: s}
	if a.settings.transition() != transitionFade || a.crossfade() != 5*time.Second || a.smartTransition() {
		t.Fatalf("kept as %d, %v", a.settings.transition(), a.crossfade())
	}
	a.settings.setTransition(transitionSmart)
	if !a.smartTransition() || a.crossfade() != 0 {
		t.Fatal("smart, and fading by a set length")
	}
	a.settings.setTransition(transitionOff)
	if a.smartTransition() || a.crossfade() != 0 {
		t.Fatal("off, and still fading")
	}
}
