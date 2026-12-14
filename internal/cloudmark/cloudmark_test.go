package cloudmark

import (
	"math"
	"testing"
)

// The cloud's lobes turn about the centres the design was drawn with: the
// small one (45, 55.5) of 9, the big one (56, 47) of 14.
func TestArcCentres(t *testing.T) {
	small := svgArc(holeStart, holeArcs[0].to, 9, true)
	big := svgArc(holeArcs[1].to, holeArcs[2].to, 14, true)
	for _, c := range []struct {
		segs []Seg
		at   Pt
		r    float64
	}{{small, Pt{45, 55.5}, 9}, {big, Pt{56, 47}, 14}} {
		for _, s := range c.segs {
			if d := math.Hypot(s.P[2].X-c.at.X, s.P[2].Y-c.at.Y); math.Abs(d-c.r) > 0.05 {
				t.Fatalf("arc point %v is %.3f from %v, want %v", s.P[2], d, c.at, c.r)
			}
		}
	}
	if s := Mark().Start; math.Abs(s.X-(CX+math.Sqrt(R*R-9))) > 1e-6 || s.Y != 47 {
		t.Fatalf("start %v", s)
	}
}

// The C is one closed outline inside the disc.
func TestMarkClosed(t *testing.T) {
	o := Mark()
	for _, s := range o.Segs {
		if p := s.P[2]; math.Hypot(p.X-CX, p.Y-CY) > R+1e-6 {
			t.Fatalf("%v outside the disc", p)
		}
	}
	last := o.Segs[len(o.Segs)-1].P[2]
	if math.Hypot(last.X-o.Start.X, last.Y-o.Start.Y) > 1e-6 {
		t.Fatalf("not closed, %v to %v", last, o.Start)
	}
}
