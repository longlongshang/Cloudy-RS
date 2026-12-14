package app

import (
	"bytes"
	_ "embed"
	"image"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/cloudmark"
)

// Where the app's source is, as the AGPL asks of a modified version, and what
// it was made from.
const (
	appSource = "https://github.com/nya-owo/cloudy"
	appOrigin = "https://github.com/egoist/mygo-cloudmusic"
)

func embeddedBitmap(b []byte) func() *ui.Bitmap {
	return sync.OnceValue(func() *ui.Bitmap {
		img, _, err := image.Decode(bytes.NewReader(b))
		if err != nil {
			log.Printf("brand: %v", err)
			return nil
		}
		return ui.NewBitmap(img)
	})
}

// markView is the icon's C alone, in one colour: what shows where a page
// has nothing to show.
func markView(c *ui.Context, size float32, color ui.Color) ui.Element {
	return ui.Box(c).Size(size, size).Draw(func(p *ui.Painter, r ui.Rect) {
		p.FillPath(markPath(cloudmark.Mark(), r.X+r.W/2, r.Y+r.H/2, r.W*.42), color)
	})
}

// aboutCard says what the app is, its version, whose it is and where its
// source is: the version said once, here, with the check for a newer one
// beside it; the links under it, a line of their own.
func (a *app) aboutCard(k *settingsKit) {
	c, ink := k.c, k.ink
	v := mygo.App.Version()
	ui.Row(c).Padding(18, 14, 14, 18).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Image(c, a.iconBitmap(a.settings.IconLook, c.Theme().Dark)).Size(56, 56).Fit(ui.Cover).Shrink(0)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, mygo.App.Name()).FontSize(18).FontWeight(700).Shrink(0)
				ui.Text(c, v).FontSize(13.5).FontFeatures("tnum").TextColor(ink.muted).SingleLine().Shrink(1).MinWidth(0)
				if strings.Contains(v, "-preview") {
					ui.Box(c).Height(20).PaddingX(8).Radius(8).Center().Shrink(0).Background(a.pal.accent.Alpha(0.14)).Children(func() {
						ui.Text(c, "预览版").FontSize(11.5).FontWeight(600).TextColor(a.pal.accent)
					})
				}
			})
			ui.Text(c, "由 nya 制作 · AGPL-3.0 开源 · 与网易云音乐官方无关").FontSize(12.5).TextColor(ink.muted).LineHeight(1.4)
		})
		if a.updates && k.button("check-updates", "检查更新", nil, false, false).Clicked() {
			a.checkForUpdates()
		}
	})
	line := ink.line.Alpha(0.75)
	ui.Row(c).Padding(6, 12, 8, 12).Gap(6).AlignItems(ui.Center).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(ui.Rect{X: r.X + 18, Y: r.Y, W: r.W - 36, H: 1}, line, 0)
	}).Children(func() {
		if aboutLink(c.Key("source"), ink, a.pal.accent, "源码").Clicked() {
			openLink(appSource)
		}
		if aboutLink(c.Key("origin"), ink, a.pal.accent, "原项目 egoist/mygo-cloudmusic").Clicked() {
			openLink(appOrigin)
		}
	})
}

// aboutLink is a link under the about card: its words and an arrow out.
func aboutLink(c *ui.Context, ink paneInk, accent ui.Color, label string) ui.Element {
	b := ui.ButtonBase(c).Height(28).PaddingX(6).Gap(4).Radius(8).AlignItems(ui.Center).Shrink(0).FocusRing(false).Label(label)
	bg := ui.Transparent
	if b.Hovered() {
		bg = ink.hover
	}
	b.Background(b.AnimateColor("bg", bg, motionHover)).TextColor(accent)
	b.Children(func() {
		ui.Text(c, label).FontSize(13).SingleLine()
		ui.Icon(c, iconExternal).Size(12, 12)
	})
	return b
}

// openLink opens a page in the browser, off the frame.
func openLink(url string) {
	go func() {
		if err := mygo.Shell.OpenExternal(url); err != nil {
			log.Printf("open %s: %v", url, err)
		}
	}()
}

// How the app comes in as it starts (1.3.2, the user's 方案 A): the app's
// icon and a glint crossing it; the C on it turning as its square fades,
// the cloud in it filling in (2026-12-09, with the C icon), a disc then that
// a record, the cat on its label, shows through as it rises; the record
// flying into the player bar's cover as the veil over the app lifts,
// landing with a ring. (Until 1.3.12 the icon was a record player, drawn
// here, its arm lifting; until 2026-12 a cat, the record rising out of it.)
// Times in ms from the start; all of it is painted by one element, by the
// time, so that the frames are painted only, however busy the first page
// is as it loads under it.
const (
	splashEnd   = 1180 * time.Millisecond
	splashTile  = 196 // the icon's side
	splashLiftR = 0.5 // the record's radius risen, of the tile
)

// splash is the start of the app (above), over the window. It takes no
// clicks, for nothing to wait on it.
func (a *app) splash(c *ui.Context) {
	if a.splashed {
		return
	}
	if a.motion != motionFull {
		a.splashed = true
		return
	}
	now := c.Now()
	if a.splashAt.IsZero() {
		a.splashAt = now
	}
	gone := now.Sub(a.splashAt)
	if gone >= splashTotal {
		a.splashed = true
		return
	}
	// A build once it is over, to take it away; the frames until then only paint.
	c.After(splashTotal - gone)
	bg, dark := a.pal.bg, a.pal.dark
	ui.Box(c.Key("splash")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Draw(func(p *ui.Painter, r ui.Rect) {
		gone := p.Now().Sub(a.splashAt)
		if gone < splashTotal {
			p.AnimationFrame()
		}
		a.drawSplash(p, r, float32(splashTime(gone).Milliseconds()), bg, dark)
	})
}

// The icon, its name under it, stays a while before the record rises off
// it and flies into the bar: 2.5 s in all (1.3.10, the user's choice; the
// 1.18 s of before went by too fast to read it).
const (
	splashHoldAt = 200 * time.Millisecond // the icon in, its name shown
	splashHold   = splashTotal - splashEnd
	splashTotal  = 2500 * time.Millisecond
)

// splashTime is where in the start's course (drawSplash's t) it is, gone
// after it began: held at splashHoldAt for splashHold.
func splashTime(gone time.Duration) time.Duration {
	switch {
	case gone <= splashHoldAt:
		return gone
	case gone <= splashHoldAt+splashHold:
		return splashHoldAt
	}
	return gone - splashHold
}

// splashCenter is where the icon stands in the window r: its middle, a
// little up for the name under it.
func splashCenter(r ui.Rect) (x, y float32) {
	return r.X + r.W/2, r.Y + r.H/2 - 22
}

// drawSplash paints the start at t ms.
func (a *app) drawSplash(p *ui.Painter, r ui.Rect, t float32, bg ui.Color, dark bool) {
	S := float32(splashTile)
	side := a.sideWidth(r.W)
	// In the middle of the window, as the veil covers all of it, the
	// sidebar too (#249: in the middle of the page beside it, it looked
	// off to the right).
	cx, cy := splashCenter(r)
	span := func(from, to float32) float32 { return clamp01((t - from) / (to - from)) }
	out3 := func(x float32) float32 { return 1 - (1-x)*(1-x)*(1-x) }
	inOut3 := func(x float32) float32 {
		if x < .5 {
			return 4 * x * x * x
		}
		y := -2*x + 2
		return 1 - y*y*y/2
	}
	back := func(x float32) float32 { const k = 1.35; y := x - 1; return 1 + (k+1)*y*y*y + k*y*y }

	// The veil over the app, lifting as the record flies, with a warm glow
	// in it about the icon, which goes as the icon does.
	veil := 1 - out3(span(640, 1000))
	if veil > 0 {
		p.Fill(r, bg.Alpha(veil), 0)
		glow := out3(span(0, 260)) * (1 - inOut3(span(380, 760))) * veil
		if glow > 0 {
			g := float32(.16)
			if dark {
				g = .26
			}
			core := ui.Rect{X: cx - 60, Y: cy - 60, W: 120, H: 120}
			p.Shadow(core, 60, 0, 0, 260, 60, splashTint(splashLook(a.settings.IconLook, dark).Mark, 1).Alpha(g*glow))
		}
	}

	// The icon, drawn here from its shape (cloudmark) so that the cloud in
	// the C can close: the square going as the cloud closes and the C
	// turns, a disc then, which the record shows through as it rises.
	look := splashLook(a.settings.IconLook, dark)
	iconIn := span(0, 200) // at rest by the hold
	baseOut := span(380, 660)
	baseAlpha := 1 - out3(baseOut)
	scale := lerp(.6, 1, back(iconIn))
	if iconIn <= 0 {
		return
	}
	w := S * scale
	tile := ui.Rect{X: cx - w/2, Y: cy - w/2, W: w, H: w}
	if baseAlpha > 0 {
		// The square shrinks a little as it goes, about its middle.
		k := lerp(1, .9, out3(baseOut))
		sq := ui.Rect{X: cx - w*k/2, Y: cy - w*k/2, W: w * k, H: w * k}
		rad := sq.W * cloudmark.TileR / cloudmark.TileW
		p.Shadow(sq, rad, 0, 18, 46, 0, splashTint(look.Mark, 0).Alpha(.22*baseAlpha))
		p.FillGradient(sq, splashGradient(look.Tile, baseAlpha), rad)
		// A glint crossing it, corner to corner.
		if g := span(180, 460); g > 0 && g < 1 {
			at := lerp(-.3, 1.3, g)
			p.FillGradient(sq, ui.LinearGradient{Angle: 135, Stops: []ui.GradientStop{
				{Color: white.Alpha(0), At: at - .14}, {Color: white.Alpha(.32 * baseAlpha), At: at}, {Color: white.Alpha(0), At: at + .14},
			}}, rad)
		}
	}

	// The C on the square, then the disc it closes into: risen over the
	// square, then into the bar.
	u := w / cloudmark.TileW // DIPs a unit of the icon's grid
	ox, oy, oR := tile.X+(cloudmark.CX-cloudmark.TileX)*u, tile.Y+(cloudmark.CY-cloudmark.TileX)*u, cloudmark.R*u
	lift := inOut3(span(380, 640))
	ux, uy, uR := cx+S*.06, cy-S*.04, S*splashLiftR
	rx, ry, R := lerp(ox, ux, lift), lerp(oy, uy, lift), lerp(oR, uR, lift)
	shade := lift
	to := a.barSpot.cover
	if to.W <= 0 {
		to = ui.Rect{X: r.X + side + 24, Y: r.Y + r.H - 70, W: 48, H: 48}
	}
	tx, ty, tR := to.X+to.W/2, to.Y+to.H/2, to.W/2
	if fly := span(620, 1000); fly > 0 {
		k := inOut3(fly)
		// An arc: up a little first, then down to the bar.
		c1x, c1y := lerp(rx, tx, .38), min(ry, ty)-80
		ax, ay, bx2, by2 := lerp(rx, c1x, k), lerp(ry, c1y, k), lerp(c1x, tx, k), lerp(c1y, ty, k)
		rx, ry, R = lerp(ax, bx2, k), lerp(ay, by2, k), lerp(R, tR, k)
		shade = lerp(shade, 0, k)
	}
	fill := inOut3(span(380, 600)) // the cloud, filling in
	record := out3(span(560, 700)) // the record, through the disc
	angle := float32(math.Mod(float64(splashTurn(t)), 360))
	// Gone into the bar's own cover as it lands.
	if land := span(1000, 1080); land < 1 && R > .5 {
		disc := ui.Rect{X: rx - R, Y: ry - R, W: 2 * R, H: 2 * R}
		if sh := .45 * (1 - land) * max(record, lift); sh > 0 {
			p.Shadow(disc, R, 0, R*(.06+.08*shade), R*(.25+.25*shade), 0, ui.RGBA(0, 0, 0, sh))
		}
		if land == 0 && record > 0 {
			drawRecord(p, disc, nil, angle)
			splashLabel(p, disc, look, angle)
		}
		if c := 1 - record; c > 0 {
			p.Transform(ui.Rotation(angle), rx, ry, func() {
				p.FillPathGradient(markPath(cloudmark.Mark(), rx, ry, R), splashGradient(look.Mark, c))
				if fill > 0 {
					p.FillPathGradient(markPath(cloudmark.Disc(), rx, ry, R), splashGradient(look.Mark, c*fill))
				}
			})
		}
	}

	// The name under the icon while it shows.
	if name := out3(span(60, 200)) * (1 - out3(span(380, 560))) * veil; name > 0 {
		ink := ui.RGBA(29, 29, 31, .82*name)
		if dark {
			ink = ui.RGBA(242, 242, 244, .86*name)
		}
		const size = 17
		w, _ := p.MeasureText(0, ui.Span{Text: "Cloudy", Size: size})
		p.Text(cx-w/2, cy+S*.5+28+8*(1-out3(span(60, 200))), "Cloudy", size, ink)
	}

	// Landing: a soft ring out of the bar's cover.
	if land := span(1000, 1180); land > 0 && land < 1 {
		g := 18 * out3(land)
		ring := ui.Rect{X: tx - tR - g, Y: ty - tR - g, W: 2 * (tR + g), H: 2 * (tR + g)}
		p.Stroke(ring, splashTint(splashLook(a.settings.IconLook, dark).Mark, 1).Alpha(.45*(1-land)), tR+g, 2)
	}
}

// splashTurn is how far, in degrees, the record has turned by t ms: still
// on the icon, spinning up as it rises, easing down to the bar's turn.
func splashTurn(t float32) float32 {
	speed := func(s float32) float32 { // turns a second
		up := 1 - (1-clamp01((s-300)/320))*(1-clamp01((s-300)/320))*(1-clamp01((s-300)/320))
		down := clamp01((s - 760) / 390)
		down = down * down * (3 - 2*down)
		return lerp(up*1.8, .35, down)
	}
	var a float32
	for s := float32(0); s < t; s += 4 {
		a += speed(s) * 4 / 1000 * 360
	}
	return a
}

// splashLook is the icon the start shows: the release's, or the solid one
// the settings may choose; the listener's own picture has no C to close,
// so its start is the release's.
func splashLook(look string, dark bool) cloudmark.Look {
	switch {
	case look == "solid" && dark:
		return cloudmark.SolidDark
	case look == "solid":
		return cloudmark.Solid
	case dark:
		return cloudmark.GradientDark
	}
	return cloudmark.Gradient
}

// splashGradient is a look's colours as the icon has them, from the top
// left down to the bottom, at alpha.
func splashGradient(stops []string, alpha float32) ui.LinearGradient {
	if len(stops) == 1 {
		stops = []string{stops[0], stops[0]}
	}
	g := ui.LinearGradient{Angle: 151}
	for i, h := range stops {
		g.Stops = append(g.Stops, ui.GradientStop{Color: ui.Hex(h).Alpha(alpha), At: float32(i) / float32(len(stops)-1)})
	}
	return g
}

// splashTint is a look's colour at its start (0) or end (1).
func splashTint(stops []string, at int) ui.Color {
	return ui.Hex(stops[min(at, len(stops)-1)])
}

// splashLabel is the start's record label: the icon's C, turning, on
// the colours of its mark.
func splashLabel(p *ui.Painter, disc ui.Rect, look cloudmark.Look, angle float32) {
	cx, cy := disc.X+disc.W/2, disc.Y+disc.H/2
	lr := disc.W * .18
	label := ui.Rect{X: cx - lr, Y: cy - lr, W: 2 * lr, H: 2 * lr}
	p.FillGradient(label, splashGradient(look.Mark, 1), lr)
	p.Transform(ui.Rotation(angle), cx, cy, func() {
		p.FillPathGradient(markPath(cloudmark.Mark(), cx, cy, lr*.62), splashGradient(look.Tile, 1))
	})
	p.Stroke(label, ui.RGBA(0, 0, 0, 0.35), lr, 1.5)
}

// markPath is an outline of the icon's grid, its disc at (x, y) of r.
func markPath(o cloudmark.Outline, x, y, r float32) *ui.Path {
	k := float64(r) / cloudmark.R
	pt := func(q cloudmark.Pt) (float32, float32) {
		return x + float32((q.X-cloudmark.CX)*k), y + float32((q.Y-cloudmark.CY)*k)
	}
	path := &ui.Path{}
	path.MoveTo(pt(o.Start))
	for _, sg := range o.Segs {
		ex, ey := pt(sg.P[2])
		if sg.Line {
			path.LineTo(ex, ey)
			continue
		}
		ax, ay := pt(sg.P[0])
		bx, by := pt(sg.P[1])
		path.CubeTo(ax, ay, bx, by, ex, ey)
	}
	return path.Close()
}
