package player

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

func gaplessPlayer(t *testing.T) (*Player, chan func()) {
	t.Helper()
	quietNavigation(t)
	oldCover := fetchCover
	fetchCover = func(netease.Track) ([]byte, error) { return nil, errors.New("no cover") }
	t.Cleanup(func() { fetchCover = oldCover })
	songURL = func(context.Context, int64, string) (*netease.Stream, error) {
		return nil, errors.New("songs come from the cache")
	}
	p, ch := navigationPlayer(t, []netease.Track{{ID: 1, Duration: 60000}, {ID: 2, Duration: 60000}})
	cacheNavigationTrack(t, p, 1)
	cacheNavigationTrack(t, p, 2)
	// What closes later — a preload, a tail — closes before the cache goes.
	t.Cleanup(func() {
		if n := p.pre; n != nil {
			p.pre = nil
			n.discard()
		}
		p.cutTail()
		for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); {
			select {
			case fn := <-ch:
				fn()
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	p.load(0)
	finishNavigation(t, p, ch)
	if p.out == nil {
		t.Fatalf("first track did not load: %s", p.err)
	}
	return p, ch
}

// waitPreload runs what the player posts until the next track's audio is in.
func waitPreload(t *testing.T, p *Player, ch chan func()) {
	t.Helper()
	if p.pre == nil {
		t.Fatal("nothing preloads")
	}
	select {
	case <-p.pre.audio:
	case <-time.After(3 * time.Second):
		t.Fatal("preload did not finish")
	}
	if p.pre.err != nil {
		t.Fatal(p.pre.err)
	}
}

// Near its end, a track loads the next, which then starts the moment it
// is asked for, without waiting for anything to load.
func TestGaplessNextStartsAtOnce(t *testing.T) {
	p, ch := gaplessPlayer(t)
	p.nearEnd(10 * time.Second)
	waitPreload(t, p, ch)
	p.Next()
	if p.Current().ID != 2 || p.out == nil || p.Loading() {
		t.Fatalf("next did not start at once: id=%d out=%v loading=%v", p.Current().ID, p.out != nil, p.Loading())
	}
	if p.pre != nil {
		t.Fatal("the preload was not taken")
	}
}

// A preload of a track no longer next is dropped, not played.
func TestGaplessStalePreloadDropped(t *testing.T) {
	p, ch := gaplessPlayer(t)
	p.nearEnd(10 * time.Second)
	waitPreload(t, p, ch)
	p.Jump(0)
	if p.pre != nil {
		t.Fatal("a preload of another track was kept")
	}
	finishNavigation(t, p, ch)
	if p.Current().ID != 1 || p.out == nil {
		t.Fatalf("jump played %d", p.Current().ID)
	}
}

// With crossfade on, the next song starts silent and rises while the one
// ending fades out under it.
func TestCrossfadeOverlaps(t *testing.T) {
	p, ch := gaplessPlayer(t)
	p.Crossfade = func() time.Duration { return 3 * time.Second }
	p.nearEnd(10 * time.Second)
	waitPreload(t, p, ch)
	p.nearEnd(2 * time.Second)
	if p.Current().ID != 2 || p.out == nil {
		t.Fatalf("crossfade did not move on: id=%d", p.Current().ID)
	}
	if p.tail == nil || p.tail.out == nil {
		t.Fatal("the song before does not fade out under the next")
	}
	if g := p.deck.gainAt(0); g > 0.01 {
		t.Fatalf("next song starts at gain %v, not faded in", g)
	}
	// Pausing cuts the tail.
	p.TogglePlay()
	if p.tail != nil {
		t.Fatal("pause left the tail playing")
	}
}

// With crossfade on but the next song not in yet, this one fades out as it
// ends, and seeking back brings it up again.
func TestCrossfadeFallbackAndSeekBack(t *testing.T) {
	p, _ := gaplessPlayer(t)
	p.Crossfade = func() time.Duration { return 3 * time.Second }
	p.nearEnd(2 * time.Second)
	if p.Current().ID != 1 || p.fadeInNext != 3*time.Second || p.endFade != p.gen {
		t.Fatalf("no fade out: id=%d fadeInNext=%v", p.Current().ID, p.fadeInNext)
	}
	p.Seek(5 * time.Second)
	if p.fadeInNext != 0 || p.endFade == p.gen {
		t.Fatal("seeking back kept the end's fade")
	}
	if p.fade.to != 1 {
		t.Fatalf("seeking back fades to %v", p.fade.to)
	}
}

// A plain fade takes no more than a quarter of either song, and one cut
// under leastFade is no fade.
func TestFadeRoom(t *testing.T) {
	s := time.Second
	for _, c := range []struct{ d, out, in, want time.Duration }{
		{5 * s, 240 * s, 240 * s, 5 * s},
		{8 * s, 20 * s, 240 * s, 5 * s},
		{8 * s, 240 * s, 12 * s, 3 * s},
		{3 * s, 3 * s, 240 * s, 0},
		{3 * s, 0, 0, 3 * s},
		{500 * time.Millisecond, 240 * s, 240 * s, 0},
	} {
		if got := fadeRoom(c.d, c.out, c.in); got != c.want {
			t.Errorf("fadeRoom(%v, %v, %v) = %v, want %v", c.d, c.out, c.in, got, c.want)
		}
	}
}

// Songs overlapping in a plain fade cross even in power, the one before
// fading out under the next as the next fades in.
func TestCrossfadeIsEvenInPower(t *testing.T) {
	p, ch := gaplessPlayer(t)
	p.Crossfade = func() time.Duration { return 3 * time.Second }
	p.nearEnd(10 * time.Second)
	waitPreload(t, p, ch)
	out := p.deck
	p.nearEnd(2 * time.Second)
	if p.tail == nil || p.deck == out {
		t.Fatal("no tail fading out")
	}
	in := p.deck
	from := out.frame(p.tail.out.Duration() - 3*time.Second)
	for i := range 11 {
		a := out.gainAt(from + out.frames(time.Duration(i)*300*time.Millisecond))
		b := in.gainAt(in.frames(time.Duration(i) * 300 * time.Millisecond))
		if pw := a*a + b*b; math.Abs(pw-1) > 1e-3 {
			t.Fatalf("at %d0%%: out %v, in %v, power %v", i, a, b, pw)
		}
	}
	if g := out.gainAt(from + out.frames(3*time.Second)); g > 1e-6 {
		t.Fatalf("the tail ends at %v, not gone", g)
	}
}

// A song so short a fade would be most of it changes as it always did.
func TestCrossfadeSkipsShortSongs(t *testing.T) {
	p, _ := gaplessPlayer(t)
	p.Crossfade = func() time.Duration { return 8 * time.Second }
	p.queue[p.order[1]].Duration = 2500
	p.nearEnd(time.Second)
	if p.endFade == p.gen || p.fadeInNext != 0 {
		t.Fatal("faded into a song too short to fade")
	}
}

// With songs set to go into each other, moving on by hand fades the song
// playing out under the next, briefly, and the next in; set to play one
// after the other, the song stops at once.
func TestSkipFades(t *testing.T) {
	for _, on := range []bool{true, false} {
		p, ch := gaplessPlayer(t)
		if on {
			p.Crossfade = func() time.Duration { return 3 * time.Second }
		}
		p.nearEnd(10 * time.Second)
		waitPreload(t, p, ch)
		if !p.out.Playing() {
			t.Fatal("not playing")
		}
		was := p.out
		p.Next()
		if p.Current().ID != 2 || p.out == nil {
			t.Fatalf("on %v: next played %d", on, p.Current().ID)
		}
		if !on {
			if p.tail != nil {
				t.Fatal("off: the song moved on from fades")
			}
			continue
		}
		if p.tail == nil || p.tail.out != was {
			t.Fatal("the song moved on from stopped at once")
		}
		p.fade.mu.Lock()
		from, to, d := p.fade.from, p.fade.to, p.fade.dur
		p.fade.mu.Unlock()
		if from != 0 || to != 1 || d != skipFade {
			t.Errorf("the next comes in from %v to %v over %v", from, to, d)
		}
		// Moving on again cuts the fade short, and fades what plays now.
		second := p.out
		p.Prev()
		if p.tail == nil || p.tail.out != second {
			t.Error("moving on again left the first fade")
		}
		finishNavigation(t, p, ch)
	}
}
