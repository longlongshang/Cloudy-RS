package app

import "time"

// crossfadeChoices are how many seconds songs may fade into each other.
var crossfadeChoices = []int{1, 2, 3, 5, 8}

// crossfadeSec is how many seconds songs fade into each other, as set.
func (a *app) crossfadeSec() int {
	if n := a.settings.CrossfadeSec; n > 0 {
		return n
	}
	return 3
}

// The ways one song goes into the next, as 歌曲过渡 picks among them.
const (
	transitionOff = iota
	transitionFade
	transitionSmart
)

// transition is how one song goes into the next.
func (s *settings) transition() int {
	switch {
	case s.SmartTransition:
		return transitionSmart
	case s.Crossfade:
		return transitionFade
	}
	return transitionOff
}

func (s *settings) setTransition(i int) {
	s.Crossfade, s.SmartTransition = i == transitionFade, i == transitionSmart
}

// crossfade is how long songs fade into each other, 0 for not at all.
func (a *app) crossfade() time.Duration {
	if a.settings.transition() != transitionFade {
		return 0
	}
	return time.Duration(a.crossfadeSec()) * time.Second
}

// smartTransition reports whether songs go into each other by how they end
// and begin.
func (a *app) smartTransition() bool { return a.settings.transition() == transitionSmart }
