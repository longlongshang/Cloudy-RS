package app

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"

	"github.com/egoist/mygo/ui"
)

// sceneSprites are the images the sets draw with, made once: a soft round
// glow, a vignette, paper grain, and the window's view for a song without
// a cover.
type sceneSprites struct {
	glow, vignette, grain *ui.Bitmap
	view                  *ui.Bitmap
	viewOf                [2]ui.Color
	// dots is 波普's halftone field at rest and at the height of a beat,
	// for a stage dotsOf big.
	dots   [2]*ui.Bitmap
	dotsOf [2]int
}

// dotsBitmaps returns the halftone field of a w by h stage, at least as
// big, as it is at rest and at the height of a beat: drawn once rather
// than as thousands of circles a frame.
func (sp *sceneSprites) dotsBitmaps(w, h float64) [2]*ui.Bitmap {
	// In steps of 128, drawn at their own size: a window being resized
	// does not make them again each frame.
	iw, ih := (int(math.Ceil(w))+127)/128*128, (int(math.Ceil(h))+127)/128*128
	if sp.dots[0] != nil && sp.dotsOf == [2]int{iw, ih} {
		return sp.dots
	}
	w, h = float64(iw), float64(ih)
	step := max(14, min(w, h)*0.03)
	for k, pulse := range [2]float64{1, 1.5} {
		img := image.NewNRGBA(image.Rect(0, 0, iw, ih))
		for row := 0; float64(row)*step < h+step; row++ {
			y := float64(row) * step
			r := step * 0.16 * pulse * (0.5 + y/h*0.7)
			for x := float64(row%2) * step / 2; x < w+step; x += step {
				for py := max(0, int(y-r-1)); py <= min(ih-1, int(y+r+1)); py++ {
					for px := max(0, int(x-r-1)); px <= min(iw-1, int(x+r+1)); px++ {
						c := clamp(r-math.Hypot(float64(px)+0.5-x, float64(py)+0.5-y)+0.5, 0, 1)
						if a := uint8(255 * c); a > img.Pix[img.PixOffset(px, py)+3] {
							img.SetNRGBA(px, py, color.NRGBA{255, 255, 255, a})
						}
					}
				}
			}
		}
		sp.dots[k] = ui.NewBitmap(img)
	}
	sp.dotsOf = [2]int{iw, ih}
	return sp.dots
}

func (sp *sceneSprites) glowBitmap() *ui.Bitmap {
	if sp.glow == nil {
		const n = 128
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				d := math.Hypot(float64(x)-n/2+0.5, float64(y)-n/2+0.5) / (n / 2)
				img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, uint8(255 * clamp(1-d, 0, 1))})
			}
		}
		sp.glow = ui.NewBitmap(img)
	}
	return sp.glow
}

func (sp *sceneSprites) vignetteBitmap() *ui.Bitmap {
	if sp.vignette == nil {
		const n = 128
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				d := math.Hypot(float64(x)/(n/2)-1, float64(y)/(n/2)-1)
				a := clamp((d-0.45)/1.25, 0, 1)
				img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, uint8(255 * a * a * (3 - 2*a))})
			}
		}
		sp.vignette = ui.NewBitmap(img)
	}
	return sp.vignette
}

func (sp *sceneSprites) grainBitmap() *ui.Bitmap {
	if sp.grain == nil {
		const n = 160
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		r := rand.New(rand.NewPCG(5, 15))
		for i := 0; i < len(img.Pix); i += 4 {
			v := uint8(r.IntN(256))
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v, v, 255
		}
		sp.grain = ui.NewBitmap(img)
	}
	return sp.grain
}

// viewBitmap is a night view of hills under a moon, in the colors of
// pal, for the window of a song without a cover.
func (sp *sceneSprites) viewBitmap(pal scenePal) *ui.Bitmap {
	if sp.view != nil && sp.viewOf == [2]ui.Color{pal.ink, pal.a} {
		return sp.view
	}
	const w, h = 320, 192
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	top, low := pal.ink.Mix(black, 0.35), pal.ink.Mix(pal.a, 0.6)
	moon := pal.a.Mix(white, 0.55)
	mx, my, mr := 0.68*w, 0.3*h, 14.0
	hills := [3]ui.Color{}
	for l := range hills {
		hills[l] = pal.ink.Mix(black, f32(0.25+float64(l)*0.22))
	}
	for y := range h {
		for x := range w {
			c := top.Mix(low, float32(y)/h)
			d := math.Hypot(float64(x)-mx, float64(y)-my)
			if d < mr {
				c = moon
			} else if g := clamp(1-(d-mr*0.8)/(mr*4.2), 0, 1); g > 0 {
				c = c.Mix(moon, f32(g*0.4))
			}
			for l := range 3 {
				base := h * (0.62 + float64(l)*0.12)
				ridge := base - math.Abs(math.Sin(float64(x)*w/320*0.0035*float64(l+1)*3.5+float64(l)*2.1))*h*(0.26-float64(l)*0.06)
				if float64(y) >= ridge {
					c = hills[l]
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{c.R, c.G, c.B, 255})
		}
	}
	sp.view, sp.viewOf = ui.NewBitmap(img), [2]ui.Color{pal.ink, pal.a}
	return sp.view
}

// image draws the part src of b into the rect at x, y, w by h.
func (g *sceneG) image(b *ui.Bitmap, src ui.Rect, x, y, w, h float64, flipY bool, tint ui.Color) {
	g.p.ImageRegion(b, src, ui.Rect{X: f32(x), Y: f32(y), W: f32(w), H: f32(h)}, ui.ImageOptions{FlipY: flipY, Tint: g.col(tint)})
}

// glow draws a soft round light of radius r.
func (g *sceneG) glow(x, y, r float64, c ui.Color) {
	g.image(g.sp.glowBitmap(), ui.Rect{}, x-r, y-r, 2*r, 2*r, false, c)
}

// vignette darkens the stage's edges, to a of c.
func (g *sceneG) vignette(a float64, c ui.Color) {
	g.image(g.sp.vignetteBitmap(), ui.Rect{}, -2, -2, g.W+4, g.H+4, false, c.Alpha(f32(a)))
}

// grain lays paper grain over the stage, a strong.
func (g *sceneG) grain(a float64) {
	b := g.sp.grainBitmap()
	const n = 160
	for y := -g.H * 0.15; y < g.H*1.15; y += n {
		for x := -g.W * 0.15; x < g.W*1.15; x += n {
			g.image(b, ui.Rect{}, x, y, n, n, false, white.Alpha(f32(a)))
		}
	}
}

// view is what the window sets look out on: the cover, or a night view,
// and how much it is darkened for white words over it.
func (g *sceneG) view() (b *ui.Bitmap, dark float64) {
	if g.art != nil && !g.art.failed && g.art.bmp != nil {
		return g.art.bmp, clamp((float64(g.art.light)-0.3)*1.3, 0, 0.6)
	}
	return g.sp.viewBitmap(g.pal), 0
}

// coverCrop is the part of b to show in a w by h rect, as a cover fills it.
func coverCrop(b *ui.Bitmap, w, h float64) ui.Rect {
	bw, bh := b.Size()
	k := max(w/float64(bw), h/float64(bh))
	sw, sh := w/k, h/k
	return ui.Rect{X: f32((float64(bw) - sw) / 2), Y: f32((float64(bh) - sh) / 2), W: f32(sw), H: f32(sh)}
}

// drawWindow is 窗景: the cover as the view through a window, reflected
// in water, with a window frame that changes from shot to shot crossing
// the words.
func (g *sceneG) drawWindow(si int) {
	W, H, t := g.W, g.H, g.t
	txt, inv := ui.Hex("#fbfaf5"), ui.Hex("#1d1a17")
	cur, last, _ := g.shotState(si)
	h := H * 0.6
	g.fillBg(g.pal.ink.Mix(black, 0.55))
	// Each shot frames the view a little differently, panning over as
	// it comes.
	type aim struct{ x, y, z float64 }
	tg := func(s *sceneShot) aim {
		if s == nil || g.still {
			return aim{z: 1.06}
		}
		return aim{(rnd(s.seed, 31) - 0.5) * W * 0.12, (rnd(s.seed, 33) - 0.5) * H * 0.04, 1.04 + rnd(s.seed, 32)*0.1}
	}
	A, B := tg(last), tg(cur)
	q := 1.0
	if !g.still {
		q = eio((t - cur.at) / min(1.4, max(cur.next-cur.at, 0.1)))
	}
	drift := 0.0
	if !g.still {
		drift = math.Sin(t*0.17) * W * 0.01
	}
	view := simT(W/2+mix(A.x, B.x, q)+drift, h+mix(A.y, B.y, q)).of(sim{s: mix(A.z, B.z, q)}).of(simT(-W/2, -h))
	b, dark := g.view()
	src := coverCrop(b, W, h)
	g.in(view, func() {
		g.image(b, src, 0, 0, W, h, false, white)
		g.rect(0, 0, W, h, ui.RGB(10, 12, 22).Alpha(f32(dark)))
		// The water: the view upside down in strips 4 high, rippling.
		amp := 1.5 + H*0.55*0.025
		for y := 0.0; y < H*0.55 && y < h; y += 4 {
			off := math.Sin(y*0.09+t*2.2*g.drift()) * (1.5 + y*0.025)
			sh := min(4, h-y)
			strip := ui.Rect{X: src.X, Y: src.Y + f32((h-y-sh)/h)*src.H, W: src.W, H: f32(sh/h) * src.H}
			g.image(b, strip, off-amp, h+y, W+amp*2, sh, true, white.Alpha(0.5))
		}
		g.rect(0, h, W, H*0.55, ui.RGB(10, 12, 22).Alpha(f32(dark*0.5)))
		g.rect(-W*0.1, h-1, W*1.2, 2, g.pal.a.Alpha(0.4))
	})
	g.drawShots(si, func(s *sceneShot, L *sceneLayout, xf shotXf, par [2]float64) []scenePan {
		// The window frame is the shot's foreground: a different pane each
		// shot, one bar through the words, moving more than the shot does.
		fw := max(10, W*0.028)
		e := g.stag(s, 0, 0.35)
		if e <= 0 {
			return nil
		}
		kind := 3
		if L != nil {
			kind = s.idx % 3
		}
		ph := rnd(s.seed, 34) * 6
		dr := 1.0
		if g.still {
			dr = 0
		}
		vx := []float64{-fw * 0.6, W - fw*0.4}
		hy := []float64{-fw * 0.5, H - fw*0.5}
		if kind == 0 || kind == 2 {
			vx = append(vx, L.cx+mix(L.x0, L.x1, 0.35+rnd(s.seed, 35)*0.3)+math.Sin(t*0.5+ph)*fw*0.8*dr-fw/2)
		}
		if kind == 1 || kind == 2 {
			hy = append(hy, L.cy+mix(L.y0, L.y1, 0.42+rnd(s.seed, 36)*0.18)+math.Sin(t*0.6+ph)*fw*0.5*dr-fw*0.4)
		}
		switch kind {
		case 0:
			hy = append(hy, H*0.16)
		case 1:
			vx = append(vx, W*0.18, W*0.82-fw)
		case 3:
			vx = append(vx, W*0.24-fw/2)
			hy = append(hy, H*0.16)
		}
		cam := g.camera(s)
		fr := g.fl(s, 1, xf).of(simT(W/2+xf.x*0.5, H/2+xf.y*0.5)).of(sim{r: cam.r * 0.5, s: 1 + (cam.s-1)*0.8}).of(simT(-W/2, -H/2))
		var pans []scenePan
		for _, x := range vx {
			pans = append(pans, pan(fr, x, -H*0.1, fw, H*1.2*e, 0))
		}
		for _, y := range hy {
			pans = append(pans, pan(fr, -W*0.1, y, W*1.2*e, fw*0.8, 0))
		}
		for _, p := range pans {
			g.fillPan(p, ui.Hex("#efe9df"))
		}
		g.in(fr, func() {
			shade := ui.Hex("#b9b0a2")
			for _, x := range vx {
				g.rect(x+fw*0.78, -H*0.1, fw*0.22, H*1.2*e, shade)
			}
			for _, y := range hy {
				g.rect(-W*0.1, y+fw*0.62, W*1.2*e, fw*0.18, shade)
			}
		})
		if L == nil {
			return nil
		}
		return pans
	}, func(s *sceneShot, L *sceneLayout, isInv bool, par [2]float64) {
		if isInv {
			g.drawLine(s, L, setWindow, inv, g.pal.a.Mix(black, 0.5), g.pal.a, par)
			return
		}
		g.drawLine(s, L, setWindow, txt, g.pal.a, g.pal.a, par)
	}, txt)
	g.vignette(0.5, black)
}

// rainPatch is the patch wiped clear on 雨窗's glass in shot s: its edge
// crosses the words.
func (g *sceneG) rainPatch(s *sceneShot, L *sceneLayout, xf shotXf) (scenePan, bool) {
	if L == nil {
		return scenePan{}, false
	}
	e := g.stag(s, 0.02, 0.4)
	if e <= 0 {
		return scenePan{}, false
	}
	W, H, t := g.W, g.H, g.t
	ph := rnd(s.seed, 51) * 6
	dr := 1.0
	if g.still {
		dr = 0
	}
	f := g.fl(s, 1, xf).of(L.frame())
	switch s.idx % 3 {
	case 0:
		hh := L.bh() * 0.9
		y := mix(L.y0, L.y1, 0.55) + math.Sin(t*0.6+ph)*L.bh()*0.1*dr
		w := (L.bw() + W*0.5) * e
		return pan(f.of(sim{x: L.bcx(), y: y, r: -0.06 * s.lean, s: 1}), -w/2, -hh/2, w, hh, hh/2), true
	case 1:
		r := max(L.bw(), L.bh()) * 0.62 * e
		x := L.bcx() + r*0.7 + math.Sin(t*0.5+ph)*L.f*0.2*dr
		return pan(f, x-r, L.bcy()+r*0.15-r, 2*r, 2*r, r), true
	default:
		ww := max(L.f*1.6, L.bw()*0.35)
		hh := H * 1.4 * e
		x := mix(L.x0, L.x1, 0.6) + math.Sin(t*0.5+ph)*L.f*0.2*dr
		return pan(f, x-ww/2, L.bcy()-hh/2, ww, hh, ww/2), true
	}
}

// drawRain is 雨窗: the cover behind misted glass, drops on it, and a
// patch wiped clear through the words.
func (g *sceneG) drawRain(si int) {
	W, H, t := g.W, g.H, g.t
	txt, inv := ui.Hex("#1c2433"), ui.Hex("#f4f6fa")
	b, dark := g.view()
	src := coverCrop(b, W*1.1, H*1.1)
	cover := func(d float64) {
		ox := 0.0
		if !g.still {
			ox = math.Sin(t*0.09) * W * 0.015
		}
		g.image(b, src, -W*0.05+ox, -H*0.05, W*1.1, H*1.1, false, white)
		g.rect(-W*0.15, -H*0.15, W*1.3, H*1.3, ui.RGB(8, 12, 24).Alpha(f32(min(0.85, d+dark))))
	}
	g.fillBg(black)
	cover(0.15)
	g.fillBg(ui.RGBA(214, 222, 234, 0.66))
	g.grain(0.05)
	g.drawShots(si, func(s *sceneShot, L *sceneLayout, xf shotXf, par [2]float64) []scenePan {
		// The drops on the glass, a batch each shot, some running down.
		g.in(g.fl(s, 1, xf), func() {
			for i := range 34 {
				r := func(o float64) float64 { return rnd(s.seed*5+float64(i), o) }
				e := 1.0
				if !g.still {
					e = eoc((t - s.t0 - float64(i)*0.02) / 0.3)
				}
				if e <= 0 {
					continue
				}
				rr := mix(1.5, 5, r(3)) * e
				x, y := r(1)*W, r(2)*H
				if r(4) < 0.25 && !g.still {
					y += max(0, t-s.t0-0.6) * mix(8, 30, r(5))
				}
				g.circle(x, y, rr, white.Alpha(0.55))
				g.circle(x+rr*0.25, y+rr*0.35, rr*0.55, ui.Hex("#2a3448").Alpha(0.35))
			}
		})
		p, ok := g.rainPatch(s, L, xf)
		if !ok {
			return nil
		}
		// The patch wiped clear: its edge crosses the words.
		g.clipIn(p.f, p.r, p.radius, func() { cover(0.25) })
		g.in(p.f, func() { g.p.Stroke(p.r, g.col(white.Alpha(0.6)), f32(p.radius), 2) })
		return []scenePan{p}
	}, func(s *sceneShot, L *sceneLayout, isInv bool, par [2]float64) {
		if isInv {
			g.drawLine(s, L, setRain, inv, g.pal.a, g.pal.a, par)
			return
		}
		g.drawLine(s, L, setRain, txt, g.pal.a.Mix(black, 0.45), txt, par)
	}, txt)
	// The rain outside, in front.
	sp := g.drift()
	for i := range 90 {
		r := func(o float64) float64 { return rnd(float64(i*13+5), o) }
		v, l := mix(500, 900, r(1))*sp, mix(10, 26, r(2))
		y := math.Mod(t*v+r(3)*H*2, H*1.3) - H*0.15
		x := r(4)*W*1.1 - W*0.05 + y*0.08
		g.line(x, y, x+l*0.08, y+l, 1, white.Alpha(f32(0.18+float64(i%3)*0.06)))
	}
	g.vignette(0.3, ui.Hex("#0a1020"))
}

// drawSky is 天空大字: clouds drifting in layers, a huge word faint on
// them, and the sun or a cloud cutting across the words.
func (g *sceneG) drawSky(si int) {
	W, H, t := g.W, g.H, g.t
	// A sky's blues, tinged with the cover's color.
	top, mid, low := ui.Hex("#1d2f5e").Mix(g.pal.a, 0.15), ui.Hex("#4f86c6").Mix(g.pal.a, 0.2), ui.Hex("#d7e8f5").Mix(g.pal.a, 0.1)
	txt, inv := white, top.Mix(black, 0.3)
	y0, y1 := -H*0.15, -H*0.15+H*1.3*0.65
	g.p.FillGradient(ui.Rect{X: f32(-W * 0.15), Y: f32(y0), W: f32(W * 1.3), H: f32(y1 - y0 + 1)}, ui.LinearGradient{From: g.col(top), To: g.col(mid), Angle: 180}, 0)
	g.p.FillGradient(ui.Rect{X: f32(-W * 0.15), Y: f32(y1), W: f32(W * 1.3), H: f32(H*1.15 - y1)}, ui.LinearGradient{From: g.col(mid), To: g.col(low), Angle: 180}, 0)
	// Three layers of cloud, the far ones slow.
	for l := range 3 {
		for i := range 7 {
			r := func(o float64) float64 { return rnd(float64(l*31+i), o) }
			v := (8 + float64(l)*16) * g.drift()
			rr := min(W, H) * (0.12 + float64(l)*0.06 + r(3)*0.08)
			m := rr * 1.8
			span := W + m*2
			x := math.Mod(r(1)*span+t*v, span) - m
			y := H * (0.12 + r(2)*0.7)
			for k := range 3 {
				size := rr * 0.75
				if k == 1 {
					size = rr
				}
				g.glow(x+float64(k-1)*rr*0.7, y+float64(k%2)*rr*0.15, size, white.Alpha(f32(0.1+float64(l)*0.05)))
			}
		}
	}
	g.drawShots(si, func(s *sceneShot, L *sceneLayout, xf shotXf, par [2]float64) []scenePan {
		// A huge word, faint on the clouds.
		ch := s.wm
		if L != nil {
			ch = s.words[s.hero].text
		}
		if ch == "" {
			ch = "空"
		}
		if r := []rune(ch); len(r) > 2 {
			ch = string(r[:2])
		}
		if e0 := g.stag(s, 0, 0.6); e0 > 0 {
			g.in(g.fl(s, e0, xf), func() {
				g.withAlpha(0.13*e0, func() {
					g.word(g.plan.text(ch), min(H*0.95, W*0.55), W*(0.35+rnd(s.seed, 52)*0.3)+(t-s.t0)*10*g.drift(), H*0.52, 0, 1, white)
				})
			})
		}
		if L == nil {
			return nil
		}
		e := g.stag(s, 0.02, 0.4)
		if e <= 0 {
			return nil
		}
		kind := s.idx % 3
		ph := rnd(s.seed, 53) * 6
		dr := 1.0
		if g.still {
			dr = 0
		}
		f := g.fl(s, 1, xf).of(L.frame())
		var p scenePan
		switch kind {
		case 0:
			r := max(L.bw(), L.bh()) * 0.7 * e
			x := L.bcx() + r*0.62 + math.Sin(t*0.5+ph)*L.f*0.2*dr
			p = pan(f, x-r, L.bcy()-r*0.25-r, 2*r, 2*r, r)
		case 1:
			w, hh := L.bw()*1.1*e, L.bh()*1.3
			x := L.bcx() - L.bw()*0.05 + math.Sin(t*0.4+ph)*L.f*0.25*dr
			p = pan(f, x, mix(L.y0, L.y1, 0.5), w, hh, hh*0.5)
		default:
			y := mix(L.y0, L.y1, 0.58) + math.Sin(t*0.7+ph)*L.bh()*0.1*dr
			p = pan(f, -W*1.2*e, y, W*2.4*e, H, 0)
		}
		g.fillPan(p, [3]ui.Color{g.pal.a.Mix(white, 0.3), white, g.pal.bg.Mix(white, 0.55)}[kind])
		g.heroFrame(setSky, s, true, white, par)
		return []scenePan{p}
	}, func(s *sceneShot, L *sceneLayout, isInv bool, par [2]float64) {
		if isInv {
			g.drawLine(s, L, setSky, inv, g.pal.b.Mix(black, 0.15), inv, par)
			return
		}
		// A soft shadow under the words, for them to read on light cloud.
		shadow := ui.RGB(8, 16, 40)
		g.in(simT(0, max(1, L.f*0.04)), func() {
			g.withAlpha(0.3, func() { g.drawLine(s, L, setSky, shadow, shadow, shadow, par) })
		})
		g.drawLine(s, L, setSky, txt, txt, g.pal.a, par)
	}, txt)
}

func init() {
	sceneDraw[setWindow] = (*sceneG).drawWindow
	sceneDraw[setRain] = (*sceneG).drawRain
	sceneDraw[setSky] = (*sceneG).drawSky
}

// sceneSetCache keeps the sets' textures and seeded props for the stage's
// size, each under a key of a type of its set's own.
type sceneSetCache struct {
	w, h  float64
	props map[any]any
}

// sceneCached returns what mk makes for key, made once for the stage's
// size.
func sceneCached[V any](g *sceneG, key any, mk func() V) V {
	c := &g.plan.sets
	if c.w != g.W || c.h != g.H || c.props == nil {
		*c = sceneSetCache{w: g.W, h: g.H, props: map[any]any{}}
	}
	if v, ok := c.props[key]; ok {
		return v.(V)
	}
	v := mk()
	c.props[key] = v
	return v
}

const sceneBeat, sceneBeatStart = 0.625, 1.0

func (g *sceneG) pulse() float64 {
	if g.still || g.t < sceneBeatStart {
		return 0
	}
	return math.Exp(-math.Mod(g.t-sceneBeatStart, sceneBeat)*9) * g.beat
}

func (g *sceneG) drift() float64 {
	if g.still {
		return 0
	}
	return 1
}

// ellipseArc puts the part of an ellipse from 0 to end into p.
func ellipseArc(p *ui.Path, rx, ry, end float64) {
	n := max(1, int(math.Ceil(end/(math.Pi/2))))
	d := end / float64(n)
	k := 4.0 / 3 * math.Tan(d/4)
	p.MoveTo(f32(rx), 0)
	for i := range n {
		a, b := float64(i)*d, float64(i+1)*d
		sa, ca := math.Sincos(a)
		sb, cb := math.Sincos(b)
		p.CubeTo(f32(rx*(ca-k*sa)), f32(ry*(sa+k*ca)), f32(rx*(cb+k*sb)), f32(ry*(sb-k*cb)), f32(rx*cb), f32(ry*sb))
	}
}

// boxStroke draws a square-cornered outline, centered on its edges.
func (g *sceneG) boxStroke(x, y, w, h, width float64, c ui.Color) {
	d := width / 2
	g.p.Stroke(ui.Rect{X: f32(x - d), Y: f32(y - d), W: f32(w + width), H: f32(h + width)}, g.col(c), 0, f32(width))
}

// segment draws a line that may run at any angle.
func (g *sceneG) segment(x0, y0, x1, y1, width float64, c ui.Color) {
	dx, dy := x1-x0, y1-y0
	g.in(sim{x: x0, y: y0, r: math.Atan2(dy, dx), s: 1}, func() {
		g.rect(0, -width/2, math.Hypot(dx, dy), width, c)
	})
}
