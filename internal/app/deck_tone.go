package app

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

// The home page's calendar takes its ground from the page around it, not
// from its covers: a deep shade of the color the page shows behind it,
// turned a little toward its own cover, so that it sits in the page
// whatever is playing and whatever the day's songs are. The cover keeps the
// glow behind its record, where it is the one bright color on the card.
// Its pages under the front one are as much the page's color as their own,
// edges of paper rather than more cards, and the calendar shows its depth,
// the pages fanning down and the board under them, only as the pointer
// comes (deckSpread).

// pageTone is the color the page shows behind the calendar, as near as the
// app can tell it: the window's color, with the listener's picture, or the
// cover playing, as they are painted over it near the top of the page. Under
// the clear glass the desktop shows through, which the app does not see.
func (a *app) pageTone() ui.Color {
	base := a.pal.bg
	switch {
	case a.pageImageOn():
		g := &a.pageImg
		if a.settings.PageImage == "" {
			g = &a.pageImgOut
		}
		// As much of it as shows this frame, its clear parts the window's.
		return g.tone.Over(base).Mix(base, 1-g.show)
	case a.settings.mainGlass():
		// As glassPageBackdrop paints it, a little below the top.
		g := &a.pageGlass
		tint := base
		if g.shown != nil {
			tint = g.shown.tint
		} else if a.chosenAccent() != "" {
			tint = a.pal.accent
		}
		if !a.pal.dark {
			tint = liftTint(tint)
		}
		tone := base.Mix(tint, 0.24)
		if g.shown != nil && len(g.shown.palette) > 0 {
			tone = tone.Mix(g.shown.palette[0], 0.32)
		}
		if !a.pal.dark {
			tone = tone.Mix(white, coverVeil(g.shown))
		}
		return tone
	}
	return base
}

// deckColors returns a calendar page's colors for its cover art on a page
// of tone: a deep and a rich shade, which white reads over, and the cover's
// own color to glow. The shades take the page's hue, turned an eighth of the
// way to the cover's, and its chroma, held low: lighter than a dark page,
// darker than a light one. A page with no hue of its own (white, black,
// gray) lends none: the shades take the cover's, faintly.
func deckColors(art *artwork, tone ui.Color) (deep, rich, glow ui.Color) {
	cc, ch := 0.0, 0.0
	if art != nil && !art.failed {
		_, cc, ch = oklchOf(art.tint)
	}
	bl, bc, bh := oklchOf(tone)
	// Darker than all but the darkest pages, a step at a time as the page
	// lightens, never a leap.
	l := min(0.2+0.3*bl, 0.38)
	var c, h float64
	if bc < deckGray {
		h, c = ch, 0.012
		if cc > deckGray*3 {
			c = 0.045
		}
	} else {
		turn := 0.0
		if cc > deckGray*3 {
			turn = 0.12
		}
		h, c = mixHue(bh, ch, turn), min(max(bc*0.6+0.035, 0.035), 0.1)
	}
	deep = ui.Oklch(float32(l), float32(c), float32(h))
	rich = ui.Oklch(float32(l+0.1), float32(c*1.15), float32(math.Mod(h+8, 360)))
	glow = ui.Oklch(0.78, float32(min(cc*1.1, 0.16)), float32(ch))
	return deep, rich, glow
}

// deckGray is the chroma under which a color counts as gray.
const deckGray = 0.012

// mixHue returns the hue t of the way from a to b, both in degrees, the
// short way round.
func mixHue(a, b, t float64) float64 {
	d := math.Mod(b-a+540, 360) - 180
	return math.Mod(a+d*t+360, 360)
}

// meanColor is img's color on the whole, as clear as it is on the whole:
// the mean of a grid of its pixels, which are premultiplied.
func meanColor(img image.Image) ui.Color {
	b := img.Bounds()
	if b.Empty() {
		return ui.Transparent
	}
	var r, g, bl, al, n uint64
	for y := range 32 {
		for x := range 32 {
			cr, cg, cb, ca := img.At(b.Min.X+(2*x+1)*b.Dx()/64, b.Min.Y+(2*y+1)*b.Dy()/64).RGBA()
			r, g, bl, al, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), al+uint64(ca), n+1
		}
	}
	if al == 0 {
		return ui.Transparent
	}
	un := func(v uint64) uint8 { return uint8(min(255, v*255/al)) }
	return ui.RGBA(un(r), un(g), un(bl), float32(al)/float32(0xffff*n))
}

// The calendar at rest and spread (deckSpread 0 to 1): how far each page
// under the front one shows at its foot, and how much of the page's color
// lies over it, the nearer page and the farther; and how dark the holes are.
const (
	deckPeekRest     = 5
	deckPaperRest    = 0.68
	deckPaperFar     = 0.82
	deckPaperOpen    = 0.2
	deckPaperOpenFar = 0.4
	deckHoleRest     = 0.26
	deckHoleOpen     = 0.5
)

// deckSpread is how far the calendar has spread, 0 at rest to 1, as the
// pointer is over it or its pages move, and fan, how far its pages have
// fanned down for it: as far in full motion, springing open as a pane a
// hover opens does; in lite motion they stay fanned, as far as the strip's
// words need, and only the colors fade; at once with motion off.
func (a *app) deckSpread(c *ui.Context, deck ui.Element) (spread, fan float32) {
	d := &a.deck
	open := deck.Hovered() || d.pulling || d.flipping || d.targeting || d.editing || d.nudging || d.stripHover
	to := b2f(open)
	switch a.motionLevel(c) {
	case motionOff:
		spread = deck.Jump("spread", to)
		fan = spread
	case motionLite:
		spread, fan = deck.AnimateTo("spread", to, motionFade), 1
	default:
		anim := growQuick
		if !open {
			anim = growClose
		}
		spread = deck.AnimateTo("spread", to, anim)
		fan = spread
	}
	d.spread = clamp01(spread)
	return d.spread, max(fan, 0)
}

// deckPaperAt is how much of the page's color lies over a page depth pages
// under the front one, depth 0 to 2 and between as pages rise, at rest or
// spread.
func deckPaperAt(depth, spread float32) float32 {
	near, far := lerp(deckPaperRest, deckPaperOpen, spread), lerp(deckPaperFar, deckPaperOpenFar, spread)
	if depth <= 1 {
		return near * max(depth, 0)
	}
	return lerp(near, far, min(depth-1, 1))
}

// deckCardShadow gives a page of the calendar its shadow, lifted as far as
// lift by the pointer over it: faint at rest, full as the calendar spreads.
func (a *app) deckCardShadow(card ui.Element, lift float32) {
	k := max(a.deck.spread, lift)
	shade := a.pal.cardShade
	card.Shadow(0, lerp(3, 14+8*lift, k), lerp(10, 34+12*lift, k), lerp(-4, -14, k), shade.Alpha(lerp(0.45, 1, k)))
}

// deckPaper lays the page's color over a page under the front one, alpha
// of it, so that it shows as an edge of paper in the page's own color.
func deckPaper(c *ui.Context, tone ui.Color, alpha float32) {
	if alpha <= 0.003 {
		return
	}
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(dailyRadius).PassThrough().Background(tone.Alpha(min(alpha, 0.95)))
}
