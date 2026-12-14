// Package cloudmark is the shape and colours of Cloudy's icon (2026-12-09):
// a disc with a cloud cut out of its right side, a "C" that hides a cloud,
// on a rounded square. icon/main.go rasterises it into the app's icons and
// the app draws it in its start (the splash), where the cloud fills in
// and the C becomes a record.
package cloudmark

import (
	"image"
	"math"

	"golang.org/x/image/vector"
)

// The geometry is on a 100 by 100 grid, as the design was drawn: the
// square from 3 to 97 with corners of 21, the disc at (52, 50) of 30.
const (
	TileX, TileW, TileR = 3.0, 94.0, 21.0
	CX, CY, R           = 52.0, 50.0, 30.0
)

// Pt is a point on the grid.
type Pt struct{ X, Y float64 }

// Seg is a piece of an outline: a line to P[2] when Line, else a cubic
// Bézier through P[0] and P[1] to P[2].
type Seg struct {
	Line bool
	P    [3]Pt
}

// Outline is a closed outline: it starts at Start and ends there.
type Outline struct {
	Start Pt
	Segs  []Seg
}

func (o *Outline) lineTo(p Pt) { o.Segs = append(o.Segs, Seg{Line: true, P: [3]Pt{p, p, p}}) }

// The cloud, as cut: its bottom on the line y = 64.5 from x = 45, the small
// lobe up to (39, 48.79), a fillet into the big lobe, which ends on the
// line y = 47; between those two lines it is open to the right, out of the
// disc. Each arc is an SVG arc: its end, radius and sweep.
var (
	holeStart = Pt{45, 64.5}
	holeArcs  = []struct {
		to    Pt
		r     float64
		sweep bool
	}{
		{Pt{39, 48.79}, 9, true},
		{Pt{42.54, 43.15}, 12, false},
		{Pt{70, 47}, 14, true},
	}
	mouthTop, mouthBottom = 47.0, 64.5
)

// Mark is the C's outline: round the disc the long way, over its top,
// left and bottom, in along the cloud's bottom, round the cloud, out along
// its top.
func Mark() Outline {
	rim := func(y float64) Pt { return Pt{CX + math.Sqrt(R*R-(y-CY)*(y-CY)), y} }
	t, b := rim(mouthTop), rim(mouthBottom)
	o := Outline{Start: t}
	a0 := math.Atan2(t.Y-CY, t.X-CX)
	a1 := math.Atan2(b.Y-CY, b.X-CX) - 2*math.Pi
	o.Segs = append(o.Segs, arcSegs(CX, CY, R, a0, a1)...)
	from := holeStart
	o.lineTo(from)
	for _, a := range holeArcs {
		o.Segs = append(o.Segs, svgArc(from, a.to, a.r, a.sweep)...)
		from = a.to
	}
	o.lineTo(t)
	return o
}

// Disc is the C's disc whole, without the cloud.
func Disc() Outline { return circle(CX, CY, R) }

// Tile is the rounded square's outline.
func Tile() Outline {
	x0, y0, x1, y1, r := TileX, TileX, TileX+TileW, TileX+TileW, TileR
	o := Outline{Start: Pt{x0 + r, y0}}
	o.lineTo(Pt{x1 - r, y0})
	o.Segs = append(o.Segs, arcSegs(x1-r, y0+r, r, -math.Pi/2, 0)...)
	o.lineTo(Pt{x1, y1 - r})
	o.Segs = append(o.Segs, arcSegs(x1-r, y1-r, r, 0, math.Pi/2)...)
	o.lineTo(Pt{x0 + r, y1})
	o.Segs = append(o.Segs, arcSegs(x0+r, y1-r, r, math.Pi/2, math.Pi)...)
	o.lineTo(Pt{x0, y0 + r})
	o.Segs = append(o.Segs, arcSegs(x0+r, y0+r, r, math.Pi, 3*math.Pi/2)...)
	return o
}

func circle(cx, cy, r float64) Outline {
	o := Outline{Start: Pt{cx + r, cy}}
	o.Segs = arcSegs(cx, cy, r, 0, 2*math.Pi)
	return o
}

// arcSegs is the arc of the circle (cx, cy, r) from angle a0 to a1 (y
// down, so a growing angle turns clockwise on screen), in cubics of at
// most a quarter turn.
func arcSegs(cx, cy, r, a0, a1 float64) []Seg {
	n := int(math.Ceil(math.Abs(a1-a0) / (math.Pi / 2)))
	if n < 1 {
		n = 1
	}
	d := (a1 - a0) / float64(n)
	h := 4.0 / 3 * math.Tan(d/4)
	segs := make([]Seg, 0, n)
	for i := range n {
		s, e := a0+float64(i)*d, a0+float64(i+1)*d
		p0 := Pt{cx + r*math.Cos(s), cy + r*math.Sin(s)}
		p3 := Pt{cx + r*math.Cos(e), cy + r*math.Sin(e)}
		segs = append(segs, Seg{P: [3]Pt{
			{p0.X - h*r*math.Sin(s), p0.Y + h*r*math.Cos(s)},
			{p3.X + h*r*math.Sin(e), p3.Y - h*r*math.Cos(e)},
			p3,
		}})
	}
	return segs
}

// svgArc is SVG's small arc from p to q of radius r, clockwise on screen
// when sweep.
func svgArc(p, q Pt, r float64, sweep bool) []Seg {
	mx, my := (p.X+q.X)/2, (p.Y+q.Y)/2
	dx, dy := q.X-p.X, q.Y-p.Y
	d := math.Hypot(dx, dy)
	if d == 0 {
		return nil
	}
	r = math.Max(r, d/2)
	h := math.Sqrt(math.Max(0, r*r-d*d/4))
	// The centre is on the chord's perpendicular, on the side that makes
	// the arc small and turn the right way.
	nx, ny := -dy/d, dx/d
	if !sweep {
		nx, ny = -nx, -ny
	}
	cx, cy := mx+nx*h, my+ny*h
	a0 := math.Atan2(p.Y-cy, p.X-cx)
	a1 := math.Atan2(q.Y-cy, q.X-cx)
	if sweep && a1 < a0 {
		a1 += 2 * math.Pi
	}
	if !sweep && a1 > a0 {
		a1 -= 2 * math.Pi
	}
	return arcSegs(cx, cy, r, a0, a1)
}

// Look is one of the icon's colourings: the square's colours and the C's,
// each one colour or a gradient from the top left down to the bottom
// (towards (0.55, 1) of its box, as drawn).
type Look struct {
	Tile, Mark []string
}

// The looks, by name: gradient (渐变, the default) and solid (纯色), each
// light and dark, and test, the warm one of builds that are not the
// release, so they are told apart beside it.
var (
	Gradient     = Look{Tile: []string{"#e9ecff", "#ffe4ea"}, Mark: []string{"#26307a", "#f08ca0"}}
	GradientDark = Look{Tile: []string{"#1d2252", "#3a2a5c"}, Mark: []string{"#8c96ff", "#ffb0c0"}}
	Solid        = Look{Tile: []string{"#eceefa"}, Mark: []string{"#3d4299"}}
	SolidDark    = Look{Tile: []string{"#1e2147"}, Mark: []string{"#aab1ff"}}
	Test         = Look{Tile: []string{"#ffeede", "#ffd9cc"}, Mark: []string{"#7a2f5a", "#ff9a5a"}}
	TestDark     = Look{Tile: []string{"#2e1a2a", "#4a2532"}, Mark: []string{"#ff9ab0", "#ffc27a"}}
)

// GradientAt is where a point (x, y) of a box (bx, by, w, h) is along the
// looks' gradient, 0 to 1.
func GradientAt(x, y, bx, by, w, h float64) float64 {
	gx, gy := 0.55*w, h
	t := ((x-bx)*gx + (y-by)*gy) / (gx*gx + gy*gy)
	return math.Max(0, math.Min(1, t))
}

// Place maps the design's 100 grid onto pixels: x*Scale+OffX, y*Scale+OffY.
type Place struct{ Scale, OffX, OffY float64 }

// OnGrid places the tile at content pixels in the middle of size.
func OnGrid(size, content int) Place {
	s := float64(content) / TileW
	off := float64(size-content)/2 - TileX*s
	return Place{s, off, off}
}

// Cover is how much of each pixel of a size square an outline, placed by
// at, covers.
func Cover(o Outline, size int, at Place) *image.Alpha {
	z := vector.NewRasterizer(size, size)
	pt := func(p Pt) (float32, float32) {
		return float32(p.X*at.Scale + at.OffX), float32(p.Y*at.Scale + at.OffY)
	}
	z.MoveTo(pt(o.Start))
	for _, s := range o.Segs {
		x, y := pt(s.P[2])
		if s.Line {
			z.LineTo(x, y)
			continue
		}
		ax, ay := pt(s.P[0])
		bx, by := pt(s.P[1])
		z.CubeTo(ax, ay, bx, by, x, y)
	}
	z.ClosePath()
	a := image.NewAlpha(image.Rect(0, 0, size, size))
	z.Draw(a, a.Bounds(), image.Opaque, image.Point{})
	return a
}
