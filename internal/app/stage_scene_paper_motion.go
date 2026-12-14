package app

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// The paper runs through the whole take. Advance it a little faster as
// a shot arrives, giving the time back by the cut. Both the offset and
// its slope vanish at the ends, even when the shots have different lengths.
func (g *sceneG) paperTime(si int) float64 {
	if g.still {
		return 0
	}
	s, _, _ := g.shotState(si)
	span := max(0.001, s.next-s.at)
	u := clamp((g.t-s.at)/span, 0, 1)
	extra := math.Sin(math.Pi * u)
	return g.amp() * (g.t + 0.16*min(3, span)*extra*extra)
}

// A raking shadow and a strip of warm light move across the sheet,
// behind the ink. Neither restarts when the words change.
func (g *sceneG) paperLight(t float64) {
	W, H := g.W, g.H
	x := W * (0.45 + 0.54*math.Sin(t*0.43-1.2))
	g.in(sim{x: x, y: H / 2, r: 0.36, s: 1}, func() {
		band := func(x, w float64, from, to ui.Color) {
			g.p.FillGradient(ui.Rect{X: f32(x), Y: f32(-H - W), W: f32(w), H: f32(2 * (H + W))}, ui.LinearGradient{From: g.col(from), To: g.col(to), Angle: 90}, 0)
		}
		shade := ui.Hex("#674929")
		sun := ui.Hex("#fff9db")
		band(-W*0.48, W*0.48, shade.Alpha(0), shade.Alpha(0.11))
		band(0, W*0.032, shade.Alpha(0.11), shade.Alpha(0))
		band(W*0.032, W*0.24, sun.Alpha(0.34), sun.Alpha(0))
	})
}

// A pale impression from the facing page, travelling past the type.
// Keep it on the emptier side, including in a column layout.
func (g *sceneG) impression(s *sceneShot, L *sceneLayout, ink ui.Color) {
	text := s.wm
	if L != nil {
		text = s.words[s.hero].text
	}
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(text))
	if r == utf8.RuneError {
		return
	}
	side := 1.0
	if L != nil && L.cx > g.W*0.5 {
		side = -1
	}
	u := 0.0
	if !g.still {
		u = g.amp() * math.Tanh((g.t-s.t0-1)*0.55)
	}
	x := g.W * (0.5 + side*(0.29-0.10*u))
	y := g.H * (0.5 + math.Sin(s.flow)*0.16*u)
	e := g.stag(s, 0, 0.65)
	g.word(g.plan.text(string(r)), min(g.H*1.08, g.W*0.82), x, y, -0.09*s.lean, 1+0.08*u, ink.Alpha(f32(0.083*e)))
}

// A continuous leaf under the shots. Lines and binding move together;
// painting the ruling once avoids a second grid during the handoff.
func (g *sceneG) ruledPaper(t float64) float64 {
	W, H := g.W, g.H
	rh := max(28, H*0.075)
	offset := -t * rh * 0.85
	shift := math.Mod(offset, rh)
	if shift > 0 {
		shift -= rh
	}
	edge := min(W, H) * (0.068 + 0.025*math.Sin(t*0.57))
	g.rect(0, 0, edge, H, ui.Hex("#d5c8ad"))
	g.rect(edge-3, 0, 3, H, black.Alpha(0.14))
	for y := shift; y < H+rh; y += rh {
		g.rect(edge, y, W, 1.2, ui.Hex("#8fa9d6").Alpha(0.55))
	}
	g.rect(edge+rh*1.85, 0, 1.5, H, penRed.Alpha(0.55))
	g.rect(edge+rh*1.93, 0, 1, H, penRed.Alpha(0.23))
	for y := shift - rh*0.5; y < H+rh; y += rh {
		x := edge + rh*0.42
		g.circle(x, y+1, rh*0.145, white)
		g.circle(x, y, rh*0.136, ui.Hex("#786d60"))
		// The folded wire catches the light above its shadow.
		g.rect(0, y, x, rh*0.105, black.Alpha(0.21))
		g.rect(0, y-rh*0.07, x, rh*0.105, ui.Hex("#685e50"))
		g.rect(0, y-rh*0.05, x, rh*0.044, ui.Hex("#e8dece"))
	}
	return offset
}

// Follow word onsets when available, blending them with the spacing on
// the page so several marks never all start on the same syllable.
func (g *sceneG) paperCue(s *sceneShot, delay, duration float64) float64 {
	if g.still {
		return 1
	}
	span := clamp(min(pace(s), s.next-s.t0), 0.5, 5)
	at := delay * span
	if n := len(s.words); n > 1 {
		onset := s.words[int(delay*float64(n-1)+0.5)].start - s.t0
		at = mix(at, clamp(onset, 0, span*0.75), 0.45)
	}
	return clamp((g.t-s.t0-at)/clamp(duration*span, 0.28, 2.4), 0, 1)
}
