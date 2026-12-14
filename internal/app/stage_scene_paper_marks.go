package app

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
)

// The paper sets' odds and ends: red pen over the main word, coffee
// rings, staples and paper clips, correction tape, a turned-up corner and
// the date in the margin (横线纸); pins and red thread between the words,
// a pinned instant photo and sticky notes (线场); ransom-note letters, a
// photo printed in halftone, a stamp, its postmark and a rubber stamp
// (剪报); and over all three, paper fibres, copier specks and ink a
// little out of register.

type (
	sceneFibresKey struct{}
	sceneSpecksKey struct{}
	sceneScreenKey struct{ w, h int }
)

var (
	penRed   = ui.Hex("#d0342c")
	penBlue  = ui.Hex("#2f4ea8")
	stampRed = ui.Hex("#c23b2f")
)

// fibres are the paper's own fibres, a tile of them.
func (g *sceneG) fibres() *ui.Bitmap {
	return sceneCached(g, sceneFibresKey{}, func() *ui.Bitmap {
		const n = 384
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		r := rand.New(rand.NewPCG(7, 21))
		for range 240 {
			x, y := r.Float64()*n, r.Float64()*n
			a, bend := r.Float64()*math.Pi, (r.Float64()-0.5)*0.12
			c := color.NRGBA{70, 52, 34, 40}
			if r.IntN(3) == 0 {
				c = color.NRGBA{255, 252, 244, 110}
			}
			for d := 0.0; d < 6+r.Float64()*22; d += 0.5 {
				a += bend
				x, y = x+math.Cos(a)*0.5, y+math.Sin(a)*0.5
				img.SetNRGBA((int(x)%n+n)%n, (int(y)%n+n)%n, c)
			}
		}
		return ui.NewBitmap(img)
	})
}

// specks are a copier's dust and the streak its drum leaves, a tile of
// them.
func (g *sceneG) specks() *ui.Bitmap {
	return sceneCached(g, sceneSpecksKey{}, func() *ui.Bitmap {
		const n = 256
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		r := rand.New(rand.NewPCG(9, 3))
		for range 60 {
			x, y, s := r.IntN(n), r.IntN(n), 1+r.IntN(2)
			c := color.NRGBA{20, 18, 16, uint8(140 + r.IntN(100))}
			for dy := range s {
				for dx := range s {
					img.SetNRGBA((x+dx)%n, (y+dy)%n, c)
				}
			}
		}
		x := r.IntN(n)
		for y := range n {
			img.SetNRGBA(x, y, color.NRGBA{20, 18, 16, 26})
		}
		return ui.NewBitmap(img)
	})
}

// Only the visible rows of the sheet need tiles, even in a transition:
// the pull-away card is itself cut to the size of the stage.
func (g *sceneG) tiled(b *ui.Bitmap, n, offset float64, c ui.Color) {
	start := math.Mod(offset, n)
	if start > 0 {
		start -= n
	}
	for y := start; y < g.H; y += n {
		for x := 0.0; x < g.W; x += n {
			g.image(b, ui.Rect{}, x, y, n, n, false, c)
		}
	}
}

// paperWear lays fibres over the stage, and a copier's specks.
func (g *sceneG) paperWear(fibres, specks, y float64) {
	g.tiled(g.fibres(), 384, y, white.Alpha(f32(fibres)))
	if specks > 0 {
		g.tiled(g.specks(), 256, y, white.Alpha(f32(specks)))
	}
}

// Place the side notes outside the lyrics' bounding box where possible.
// A column leaves a side free; a wide line leaves room above or below.
func (g *sceneG) aside(L *sceneLayout, s *sceneShot, o float64) (float64, float64) {
	x, y := g.W*(0.78+(rnd(s.seed, o)-0.5)*0.1), g.H*(0.2+rnd(s.seed, o+1)*0.6)
	if L == nil {
		return x, y
	}
	box := g.panBox(L.frame(), ui.Rect{X: f32(L.x0), Y: f32(L.y0), W: f32(L.bw()), H: f32(L.bh())})
	left, right, top, bottom := box[0], g.W-box[2], box[1], g.H-box[3]
	if max(left, right) >= max(top, bottom) {
		x = clamp(max(left, right)*0.48, g.W*0.13, g.W*0.26)
		if right > left {
			x = g.W - x
		}
	} else {
		y = clamp(max(top, bottom)*0.5, g.H*0.13, g.H*0.26)
		if bottom > top {
			y = g.H - y
		}
	}
	return x, y
}

// halfTurn adds half a circle about (cx, cy) to p, from its left over
// its top to its right, or under, from its right to its left.
func halfTurn(p *ui.Path, cx, cy, r float64, over bool) {
	const k = 0.5523
	d := -r
	if !over {
		d, r = r, -r
	}
	p.CubeTo(f32(cx-r), f32(cy+d*k), f32(cx-r*k), f32(cy+d), f32(cx), f32(cy+d))
	p.CubeTo(f32(cx+r*k), f32(cy+d), f32(cx+r), f32(cy+d*k), f32(cx+r), f32(cy))
}

// cursive is a line of loops, as a word written in a hurry is from far
// off: n loops over w.
func cursive(p *ui.Path, x, y, w, h float64, n int) {
	steps := n * 10
	for i := 0; i <= steps; i++ {
		u := float64(i) / float64(steps) * float64(n) * 2 * math.Pi
		px := x + w*u/(float64(n)*2*math.Pi) - h*0.45*math.Sin(u)
		py := y - h*0.5*math.Cos(u) + h*0.15*math.Sin(u*0.37)
		if i == 0 {
			p.MoveTo(f32(px), f32(py))
		} else {
			p.LineTo(f32(px), f32(py))
		}
	}
}

// penMarks marks the main word in red pen as it is sung: a ring about
// it, a tick by it over two lines under it, or a wavy line under it, the
// shot telling which.
func (g *sceneG) penMarks(s *sceneShot, L *sceneLayout) {
	x, y, w, h, ok := L.heroBox()
	if !ok {
		return
	}
	q := 1.0
	if !g.still {
		q = eoc((g.t - s.words[s.hero].start) / 0.45)
	}
	if q <= 0 {
		return
	}
	lw := max(2, L.f*0.035)
	g.in(L.frame(), func() {
		var p ui.Path
		switch s.idx % 3 {
		case 0:
			ellipseArc(&p, w*0.6, h*0.64, math.Pi*2.15)
			g.in(sim{x: x + w/2, y: y + h/2, r: -0.1 * s.lean, s: 1}, func() {
				g.p.StrokePath(p.Trim(0, f32(q)), f32(lw), g.col(penRed))
			})
		case 1:
			tx, ty := x+w+h*0.08, y+h*0.5
			p.MoveTo(f32(tx), f32(ty)).LineTo(f32(tx+h*0.16), f32(ty+h*0.26)).LineTo(f32(tx+h*0.5), f32(ty-h*0.42))
			for i, d := range [2]float64{1.02, 1.12} {
				p.MoveTo(f32(x+w*0.02*float64(i)), f32(y+h*d)).LineTo(f32(x+w*(0.98-0.06*float64(i))), f32(y+h*d-h*0.03))
			}
			g.p.StrokePath(p.Trim(0, f32(q)), f32(lw), g.col(penRed))
		default:
			n := max(3, int(w/(h*0.3)))
			for i := 0; i <= n*4; i++ {
				px, py := x+w*float64(i)/float64(n*4), y+h*1.04+math.Sin(float64(i)*math.Pi/2)*h*0.05
				if i == 0 {
					p.MoveTo(f32(px), f32(py))
				} else {
					p.LineTo(f32(px), f32(py))
				}
			}
			g.p.StrokePath(p.Trim(0, f32(q)), f32(lw), g.col(penRed))
		}
	})
}

// coffeeRing is a cup's stain on the page, r round.
func (g *sceneG) coffeeRing(x, y, r, seed float64) {
	c := ui.Hex("#8a5a2b")
	g.circle(x, y, r, c.Alpha(0.05))
	g.ring(x, y, r, r*0.06, c.Alpha(0.2))
	g.ring(x+r*0.04, y-r*0.03, r*0.96, r*0.025, c.Alpha(0.14))
	a := rnd(seed, 1) * 2 * math.Pi
	g.circle(x+math.Cos(a)*r*1.12, y+math.Sin(a)*r*1.12, r*0.06, c.Alpha(0.16))
	g.circle(x+math.Cos(a+0.3)*r*1.25, y+math.Sin(a+0.3)*r*1.25, r*0.03, c.Alpha(0.14))
}

// staple is a staple w long through the paper.
func (g *sceneG) staple(x, y, w, rot float64) {
	g.in(sim{x: x, y: y, r: rot, s: 1}, func() {
		g.rect(-w/2+1, -0.6, w, 3.4, black.Alpha(0.18))
		g.rect(-w/2, -1.7, w, 3.4, ui.Hex("#8e959c"))
		g.rect(-w/2, -1.7, w, 1.2, ui.Hex("#dfe3e6"))
	})
}

// paperclip is a clip l long over the paper's edge.
func (g *sceneG) paperclip(x, y, l, rot float64) {
	R := l * 0.16
	var p ui.Path
	p.MoveTo(f32(-0.6*R), f32(0.1*l)).LineTo(f32(-0.6*R), f32(-0.25*l))
	halfTurn(&p, 0, -0.25*l, 0.6*R, true)
	p.LineTo(f32(0.6*R), f32(0.4*l))
	halfTurn(&p, -0.2*R, 0.4*l, 0.8*R, false)
	p.LineTo(f32(-R), f32(-0.4*l))
	halfTurn(&p, 0, -0.4*l, R, true)
	p.LineTo(f32(R), f32(0.25*l))
	g.in(sim{x: x + 2, y: y + 3, r: rot, s: 1}, func() { g.p.StrokePath(&p, f32(l*0.035), g.col(black.Alpha(0.2))) })
	g.in(sim{x: x, y: y, r: rot, s: 1}, func() { g.p.StrokePath(&p, f32(l*0.035), g.col(ui.Hex("#9aa3ab"))) })
}

// correction is a strip of correction tape over a word gone wrong, and
// the word written again on it.
func (g *sceneG) correction(x, y, w, rot, q float64) {
	h := w * 0.22
	g.in(sim{x: x, y: y, r: rot, s: 1}, func() {
		var under, over ui.Path
		cursive(&under, -w*0.62, 0, w*1.2, h*0.5, 7)
		g.p.StrokePath(&under, 1.8, g.col(penBlue.Alpha(0.75)))
		tape := w * eoc(q/0.65)
		g.rect(-w/2+2, -h/2+3, tape, h, black.Alpha(0.12))
		g.rect(-w/2, -h/2, tape, h, ui.Hex("#c9c6bd"))
		g.rect(-w/2+1, -h/2+1, max(0, tape-2), h-2, white)
		cursive(&over, -w*0.38, -h*0.05, w*0.72, h*0.55, 5)
		g.p.StrokePath(over.Trim(0, f32(eio((q-0.42)/0.58))), 1.8, g.col(penBlue))
	})
}

// curl turns up the page's bottom right corner, size across.
func (g *sceneG) curl(size float64, paper ui.Color) {
	W, H := g.W, g.H
	var gone, flap, shade ui.Path
	gone.MoveTo(f32(W-size), f32(H+2)).LineTo(f32(W+2), f32(H+2)).LineTo(f32(W+2), f32(H-size)).Close()
	g.p.FillPath(&gone, g.col(ui.Hex("#4a3d2f")))
	shade.MoveTo(f32(W-size*1.08), f32(H)).QuadTo(f32(W-size*0.9), f32(H-size*0.9), f32(W), f32(H-size*1.08)).Close()
	g.p.FillPath(&shade, g.col(black.Alpha(0.1)))
	flap.MoveTo(f32(W-size), f32(H)).QuadTo(f32(W-size*0.78), f32(H-size*0.78), f32(W), f32(H-size)).
		QuadTo(f32(W-size*0.62), f32(H-size*0.62), f32(W-size), f32(H)).Close()
	g.p.FillPath(&flap, g.col(paper.Mix(black, 0.1)))
}

// The folio belongs to the section, not the shot (or the wall clock).
func (g *sceneG) margin(x, y float64, si int) {
	page := strconv.Itoa(si+1) + "/" + strconv.Itoa(len(g.plan.secs))
	g.word(g.plan.text(page), g.H*0.04, x, y, -0.1, 1, penBlue.Alpha(0.7))
}

// pin is a push pin's round head, r across, pressed in by press, 0 to 1.
func (g *sceneG) pin(x, y, r, press float64, c ui.Color) {
	k := 1 + (1-press)*0.7
	g.circle(x+r*0.35*k, y+r*0.5*k, r*k, black.Alpha(f32(0.25*press)))
	g.circle(x, y, r*k, c)
	g.circle(x-r*0.3*k, y-r*0.3*k, r*0.3*k, white.Alpha(0.6))
}

// pinned pins the words with red thread from one to the next: a pin is
// pressed in as its word is sung, on the beat, and the thread runs on to
// it.
func (g *sceneG) pinned(s *sceneShot, L *sceneLayout) {
	n := len(L.items)
	if n == 0 {
		return
	}
	pick := map[int]bool{0: true, n - 1: true, n / 2: true}
	for i, it := range L.items {
		if it.hero {
			pick[i] = true
		}
	}
	heads := [3]ui.Color{penRed, ui.Hex("#e8b923"), penBlue}
	r := max(5, L.f*0.11)
	g.in(L.frame(), func() {
		var lx, ly float64
		have := false
		for i, it := range L.items {
			if !pick[i] {
				continue
			}
			u := g.t - s.words[it.wi].start
			if g.still {
				u = 1
			}
			if u < 0 {
				break
			}
			c, sn := math.Cos(it.rot), math.Sin(it.rot)
			px, py := it.cx+sn*it.size*0.58, it.cy-c*it.size*0.58
			if have {
				e := eoc(u / 0.3)
				mx, my := (lx+px)/2, (ly+py)/2+math.Hypot(px-lx, py-ly)*0.08
				ex, ey := mix(lx, mx, min(1, e*2)), mix(ly, my, min(1, e*2))
				g.segment(lx, ly, ex, ey, 1.4, penRed.Alpha(0.85))
				if e > 0.5 {
					g.segment(mx, my, mix(mx, px, e*2-1), mix(my, py, e*2-1), 1.4, penRed.Alpha(0.85))
				}
			}
			g.pin(px, py, r, eoc(u/0.12), heads[i%3])
			lx, ly, have = px, py, true
		}
	})
}

// polaroid is an instant photo of the cover, pinned up, size wide.
func (g *sceneG) polaroid(x, y, size, rot, q float64) {
	b, _ := g.view()
	h := size * 1.18
	in := size * 0.06
	g.in(sim{x: x, y: y, r: rot, s: mix(1.15, 1, q)}, func() {
		g.rect(-size/2+4, -h/2+6, size, h, black.Alpha(0.2))
		g.rect(-size/2, -h/2, size, h, ui.Hex("#fbfaf6"))
		ps := size - 2*in
		g.image(b, coverCrop(b, ps, ps), -ps/2, -h/2+in, ps, ps, false, white)
		g.pin(0, -h/2+in*0.6, max(5, size*0.04), q, penRed)
	})
}

// sticky is a yellow note, size square, with a few lines on it.
func (g *sceneG) sticky(x, y, size, rot, q float64) {
	g.in(sim{x: x, y: y, r: rot, s: mix(1.1, 1, q)}, func() {
		g.rect(-size/2+3, -size/2+5, size, size, black.Alpha(0.16))
		g.rect(-size/2, -size/2, size, size, ui.Hex("#f6df6b"))
		g.rect(-size/2, -size/2, size, size*0.12, ui.Hex("#eccf4f"))
		for i := range 3 {
			var p ui.Path
			cursive(&p, -size*0.36, -size*0.12+float64(i)*size*0.2, size*(0.66-float64(i)*0.14), size*0.08, 4-i)
			g.p.StrokePath(p.Trim(0, f32(clamp(q*3-float64(i), 0, 1))), 1.6, g.col(penBlue))
		}
	})
}

// ransom draws it as letters cut from different papers, each on its own
// scrap, at its own size and slant.
func (g *sceneG) ransom(it *sceneItem, x, y, rot, k float64, c ui.Color) {
	papers := [5]ui.Color{white, ui.Hex("#e8e2d4"), g.pal.a, ui.Hex("#161616"), ui.Hex("#cdb48a")}
	// The clipping stays white even when it crosses the black panel.
	if c == white {
		c = penRed
	}
	inks := [5]ui.Color{c, ui.Hex("#161616"), white, white, ui.Hex("#161616")}
	rs := []rune(strings.TrimSpace(it.t.s))
	type letter struct {
		t       *sceneText
		w, size float64
		paper   int
	}
	ls := make([]letter, len(rs))
	total := 0.0
	for i, r := range rs {
		sd := float64(it.wi)*17 + float64(i)
		size := it.size * k * (0.86 + rnd(sd, 401)*0.28)
		if unicode.IsSpace(r) {
			ls[i] = letter{w: size * 0.3}
		} else {
			t := g.plan.text(string(r))
			ls[i] = letter{t, t.w * size / sceneRef, size, int(rnd(sd, 402) * 5)}
		}
		total += ls[i].w + it.size*k*0.08
	}
	g.in(sim{x: x, y: y, r: rot, s: 1}, func() {
		lx := -total / 2
		for i, l := range ls {
			if l.t == nil {
				lx += l.w + it.size*k*0.08
				continue
			}
			sd := float64(it.wi)*17 + float64(i)
			cx := lx + l.w/2
			w, h := l.w+l.size*0.2, l.size*1.04
			// A scrap of one shape, stretched to the letter: its torn edge
			// is made once for the few shapes there are.
			ar := math.Round(h/w*4) / 4
			p := g.torn(100, 100*ar, math.Floor(sd))
			g.in(sim{x: cx, y: (rnd(sd, 403) - 0.5) * l.size * 0.12, r: (rnd(sd, 404) - 0.5) * 0.3, s: 1}, func() {
				g.p.Transform(ui.Scaling(f32(w/100), f32(h/100/ar)), 0, 0, func() {
					g.in(simT(4, 5), func() { g.p.FillPath(p, g.col(black.Alpha(0.22))) })
					g.p.FillPath(p, g.col(papers[l.paper]))
				})
				g.word(l.t, l.size, 0, 0, 0, 1, inks[l.paper])
			})
			lx += l.w + it.size*k*0.08
		}
	})
}

// halftone is a newspaper photo of the cover: printed in dots, w by h,
// with its caption under it.
func (g *sceneG) halftone(x, y, w, h, rot, q float64) {
	b, _ := g.view()
	key := sceneScreenKey{int(w/8) * 8, int(h/8) * 8}
	screen := sceneCached(g, key, func() *ui.Bitmap {
		iw, ih := max(key.w, 8), max(key.h, 8)
		img := image.NewNRGBA(image.Rect(0, 0, iw, ih))
		const pitch = 5.0
		for py := range ih {
			for px := range iw {
				// The screen turned 45 degrees, as a press's black is.
				u, v := (float64(px)+float64(py))/math.Sqrt2/pitch, (float64(px)-float64(py))/math.Sqrt2/pitch
				d := math.Hypot(u-math.Round(u), v-math.Round(v))
				a := clamp((d-0.34)*6, 0, 1)
				img.SetNRGBA(px, py, color.NRGBA{233, 228, 216, uint8(a * 255)})
			}
		}
		return ui.NewBitmap(img)
	})
	g.in(sim{x: x, y: y, r: rot, s: mix(1.12, 1, q)}, func() {
		pw, ph := float64(key.w), float64(key.h)
		g.rect(-pw/2-8+4, -ph/2-8+6, pw+16, ph+16+ph*0.2, black.Alpha(0.2))
		g.rect(-pw/2-8, -ph/2-8, pw+16, ph+16+ph*0.2, ui.Hex("#e9e4d8"))
		g.image(b, coverCrop(b, pw, ph), -pw/2, -ph/2, pw, ph, false, ui.Hex("#a9a297"))
		g.image(screen, ui.Rect{}, -pw/2, -ph/2, pw, ph, false, white)
		g.rect(-pw/2, ph/2+ph*0.06, pw*0.8, ph*0.035, black.Alpha(0.35))
		g.rect(-pw/2, ph/2+ph*0.12, pw*0.55, ph*0.03, black.Alpha(0.25))
	})
}

// stamp is a postage stamp, size wide, with a postmark over its corner.
func (g *sceneG) stamp(x, y, size, rot, q float64, ground ui.Color) {
	h := size * 1.22
	g.in(sim{x: x, y: y, r: rot, s: mix(1.2, 1, q)}, func() {
		g.rect(-size/2+3, -h/2+4, size, h, black.Alpha(0.18))
		g.rect(-size/2, -h/2, size, h, ui.Hex("#fbfaf4"))
		// The perforations: the ground through the paper's edge.
		r, step := size*0.035, size*0.1
		for d := step / 2; d < size; d += step {
			g.circle(-size/2+d, -h/2, r, ground)
			g.circle(-size/2+d, h/2, r, ground)
		}
		for d := step / 2; d < h; d += step {
			g.circle(-size/2, -h/2+d, r, ground)
			g.circle(size/2, -h/2+d, r, ground)
		}
		in := size * 0.1
		g.rect(-size/2+in, -h/2+in, size-2*in, h-2*in, g.pal.a)
		g.word(g.plan.text("8"), size*0.42, 0, -h*0.08, 0, 1, white)
		g.word(g.plan.text("分"), size*0.16, size*0.18, h*0.25, 0, 1, white)
		// The postmark, struck over the corner a little crooked.
		mx, my, mr := size*0.42, -h*0.3, size*0.36
		ink := ui.Hex("#1d1b19").Alpha(0.55)
		g.ring(mx, my, mr, 1.6, ink)
		g.ring(mx, my, mr*0.7, 1.2, ink)
		for i := range 3 {
			var p ui.Path
			yy := my - mr*0.4 + float64(i)*mr*0.4
			p.MoveTo(f32(mx+mr*1.05), f32(yy))
			for j := 1; j <= 8; j++ {
				p.LineTo(f32(mx+mr*1.05+float64(j)*mr*0.22), f32(yy+math.Sin(float64(j)*math.Pi/2)*mr*0.09))
			}
			g.p.StrokePath(&p, 1.4, g.col(ink))
		}
	})
}

// rubberStamp strikes 已刊 in red by the main word as it is sung.
func (g *sceneG) rubberStamp(s *sceneShot, L *sceneLayout) {
	x, y, w, _, ok := L.heroBox()
	if !ok {
		return
	}
	u := g.t - s.words[s.hero].start
	if g.still {
		u = 1
	}
	if u < 0 {
		return
	}
	e := eoc(u / 0.16)
	sh, sw := L.f*0.85, L.f*0.85*1.9
	g.in(L.frame(), func() {
		g.in(sim{x: x + w - sw*0.25, y: y - sh*0.15, r: -0.22 * s.lean, s: 1 + (1-e)*0.9}, func() {
			g.withAlpha(0.85*clamp(e*2, 0, 1), func() {
				g.p.Stroke(ui.Rect{X: f32(-sw / 2), Y: f32(-sh / 2), W: f32(sw), H: f32(sh)}, g.col(stampRed), f32(sh*0.12), f32(max(2, sh*0.07)))
				g.p.Stroke(ui.Rect{X: f32(-sw/2 + sh*0.12), Y: f32(-sh/2 + sh*0.12), W: f32(sw - sh*0.24), H: f32(sh * 0.76)}, g.col(stampRed), f32(sh*0.06), 1.2)
				g.word(g.plan.text("已刊"), sh*0.5, 0, 0, 0, 1, stampRed)
			})
		})
	})
}
