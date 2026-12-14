package lyrics

import (
	"testing"
	"time"
)

func TestSungAt(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	words := []Word{
		{Text: "a", Start: ms(1000), End: ms(1400)},
		{Text: "b", Start: ms(1600), End: ms(2000)}, // a gap of 200 ms before it
		{Text: "c", Start: ms(1900), End: ms(2600)}, // b runs past its start
		{Text: "d", Start: ms(2600), End: ms(2600)}, // no time at all
	}
	cases := []struct {
		pos   int
		wantI int
		wantF float64
	}{
		{999, -1, 0},
		{1000, 0, 0},
		{1100, 0, 0.25},
		{1400, 0, 1},
		{1500, 0, 1}, // held in the gap, not creeping into b
		{1600, 1, 0},
		{1750, 1, 0.5}, // b ends where c begins, at 1900
		{1900, 2, 0},
		{2250, 2, 0.5},
		{2600, 3, 1},
		{9000, 3, 1},
	}
	for _, c := range cases {
		i, f := SungAt(words, ms(c.pos))
		if i != c.wantI || abs(f-c.wantF) > 1e-9 {
			t.Errorf("SungAt(%d ms) = %d, %.3f; want %d, %.3f", c.pos, i, f, c.wantI, c.wantF)
		}
	}
	if i, _ := SungAt(nil, ms(5)); i != -1 {
		t.Errorf("no words: got %d", i)
	}
}

// The singing never moves back as time goes on, whatever the times.
func TestSungAtOnlyMovesOn(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	words := []Word{
		{Start: ms(0), End: ms(500)},
		{Start: ms(300), End: ms(400)},
		{Start: ms(400), End: ms(1200)},
		{Start: ms(1300), End: ms(1250)},
		{Start: ms(1400), End: ms(1800)},
	}
	last := -1.0
	for p := -100; p < 2000; p += 7 {
		i, f := SungAt(words, ms(p))
		at := float64(i) + f
		if at < last {
			t.Fatalf("at %d ms the singing went back, from %.3f to %.3f", p, last, at)
		}
		last = at
	}
}

func TestInked(t *testing.T) {
	for text, want := range map[string]string{"hello ": "hello", "爱": "爱", "  ": "", "a　": "a", "don't ": "don't"} {
		if got := text[:Inked(text)]; got != want {
			t.Errorf("Inked(%q) leaves %q, want %q", text, got, want)
		}
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
