package app

import (
	"encoding/json"
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"netease-music-mygo/internal/player"
)

// 隐现 (latent) is a scene of the living backdrop after Folia's of that
// name (chthollyphile/folia-major, AGPL-3.0, as Cloudy is): a mesh of the
// cover's colors flowing under a band of light drawn in two colors by
// ordered dithering, square pixels laid out by a 4×4 Bayer matrix, which
// gives it the grain of a printed page or a screen of characters. The
// dithered band lies over the mesh in soft light, and a veil of the
// ground over both keeps it dark enough for white to read.
//
// The two patterns are Paper's (github.com/paper-design/shaders, the
// MeshGradient and the Dithering of shape warp, Apache-2.0), rewritten
// here; how they are layered and how they take the music is Folia's
// (src/components/visualizer/backgrounds/latent), with three changes: the
// pixels keep their size whatever the bass, as the grid laid out again on
// each beat flickered; they are a whole number of the display's pixels,
// which at 125% or 150% would otherwise be one wide and one narrow by
// turns; and the colors are made as deep as the other scenes', so that a
// dull cover does not make the screen muddy.
//
// The mesh is soft, so it is painted at half the window's size, as the
// other scenes are; the grain is not, so the second pass, at the
// display's own pixels, reads the mesh and lays the grain and the veil
// over it. The CPU, painting for want of a GPU, paints the mesh alone.

// latentMesh is the mesh: six colors, each a spot moving on a course of
// its own, weighted by their distance from the point to the -3.5th power,
// the plane warped twice by sines and turned about the middle.
const latentMesh = `
func meshAt(p vec2, size vec2) vec3 {
	q := (p - 0.5*size) / MeshZoom
	uv := vec2(q.x, -q.y)/min(size.x, size.y) + 0.5
	t := 0.5 * (MeshTime + 41.5)
	rad := smoothstep(0.0, 1.0, length(uv-0.5))
	ce := 1.0 - rad
	for i := 1; i <= 2; i++ {
		fi := float(i)
		uv.x += Distortion * ce / fi * sin(t+fi*0.4*smoothstep(0.0, 1.0, uv.y)) * cos(0.2*t+fi*2.4*smoothstep(0.0, 1.0, uv.y))
		uv.y += Distortion * ce / fi * cos(t+fi*2.0*smoothstep(0.0, 1.0, uv.x))
	}
	a := -3.0 * Swirl * rad
	d := uv - 0.5
	ur := vec2(cos(a)*d.x-sin(a)*d.y, sin(a)*d.x+cos(a)*d.y) + 0.5
	var cs [6]vec3
	cs[0] = C0.rgb
	cs[1] = C1.rgb
	cs[2] = C2.rgb
	cs[3] = C3.rgb
	cs[4] = C4.rgb
	cs[5] = C5.rgb
	col := vec3(0)
	tw := 0.0
	for i := 0; i < 6; i++ {
		fi := float(i)
		pa := fi * 0.37
		pb := 0.6 + fract(fi/3.0)*0.9
		pc := 0.8 + fract((fi+1.0)/4.0)
		at := 0.5 + 0.5*vec2(sin(t*pb+pa), cos(t*pc+pa*1.5))
		w := 1.0 / (pow(length(ur-at), 3.5) + 0.001)
		col += cs[i] * w
		tw += w
	}
	col /= tw
	l := dot(col, vec3(0.2126, 0.7152, 0.0722))
	return clamp(mix(vec3(l), col, Sat)*Bri, 0.0, 1.0)
}
`

const latentMeshUniforms = `
var MeshTime float
var MeshZoom float
var Distortion float
var Swirl float
var Sat float
var Bri float
var C0 vec4
var C1 vec4
var C2 vec4
var C3 vec4
var C4 vec4
var C5 vec4
`

// latentMeshSource paints the mesh alone, into the half-size canvas.
const latentMeshSource = `package main
` + latentMeshUniforms + latentMesh + `
func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(meshAt(pos, rectSize()), 1)
}
`

// latentSource paints the scene: the mesh, read from image 0 where Split
// says it was painted there, or painted here; over it, where Grain says,
// the dithered band in soft light; and the veil of the ground. Mode 1
// paints the band alone, over the ground and as it is, 2 the mesh alone.
// Positions are in the display's pixels, Scale of them to a DIP; Snap
// makes the grain's pixels a whole number of them.
const latentSource = `package main
` + latentMeshUniforms + `
var Time float
var Px float
var Scale float
var GrainZoom float
var Opacity float
var Over float
var Grain float
var Split float
var Mode float
var Snap float
var Back vec4
var Front vec4
var Bg vec4
` + latentMesh + `
// warpAt is the band at cell, the middle of a pixel of the grain in DIPs
// from the middle of the picture, up positive: the plane warped five
// times by cosines, light along a line across it and fading to each side.
func warpAt(cell vec2) float {
	su := (cell/GrainZoom/0.6 + 0.5) * 0.003
	t := 0.5 * Time
	for i := 1; i < 6; i++ {
		fi := float(i)
		su.x += 0.6 / fi * cos(fi*2.5*su.y+t)
		su.y += 0.6 / fi * cos(fi*1.5*su.x+t)
	}
	sh := 0.15 / max(0.001, abs(sin(t-su.y-su.x)))
	return smoothstep(0.02, 1.0, sh)
}

// bayer2 is the 2×2 Bayer matrix (0 2 / 3 1) at x, y, each 0 or 1.
func bayer2(x float, y float) float {
	return mod(2.0*x+3.0*y, 4.0)
}

// bayer4 is the 4×4 Bayer matrix, of 0 to 15/16, at the pixel c of the
// grain: the 2×2 one within each square of four, and again across them.
func bayer4(c vec2) float {
	q := mod(c, 4.0)
	lo := mod(q, 2.0)
	hi := floor(q / 2.0)
	return (4.0*bayer2(lo.x, lo.y) + bayer2(hi.x, hi.y)) / 16.0
}

// softLight is CSS's soft-light of s over b.
func softLight(b vec3, s vec3) vec3 {
	d := mix(((16.0*b-12.0)*b+4.0)*b, sqrt(b), step(0.25, b))
	return mix(b-(1.0-2.0*s)*b*(1.0-b), b+(2.0*s-1.0)*(d-b), step(0.5, s))
}

func Fragment(dst vec4, pos vec2) vec4 {
	size := rectSize()
	col := Bg.rgb
	if Mode < 0.5 || Mode > 1.5 {
		if Split > 0.5 {
			col = image0Sample(pos / size * image0Size()).rgb
		} else {
			col = meshAt(pos, size)
		}
	}
	if Grain > 0.5 && Mode < 1.5 {
		px := max(0.5, Px*Scale)
		if Snap > 0.5 {
			px = max(1.0, floor(px+0.5))
		}
		g := (pos - 0.5*size) / px
		cell := (floor(g) + 0.5) * px / Scale
		res := step(0.5, warpAt(vec2(cell.x, -cell.y))+bayer4(floor(g))-0.5)
		band := mix(Back.rgb, Front.rgb, res)
		if Mode > 0.5 {
			col = mix(col, band, Opacity)
		} else {
			col = mix(col, softLight(col, band), Opacity)
		}
	}
	col = mix(col, Bg.rgb, Over)
	return vec4(col, 1)
}
`

var (
	latentMeshShader = sync.OnceValue(func() *shader.Shader { return shader.MustCompile(latentMeshSource) })
	latentShader     = sync.OnceValue(func() *shader.Shader { return shader.MustCompile(latentSource) })
)

// The scene as Folia sets it out: the grain's pixels in DIPs, how much of
// it shows over the mesh, the veil, and how fast each layer flows, still
// and at the height of a beat.
const (
	latentPx         = 2.5
	latentOpacity    = 0.55
	latentOver       = 0.35
	latentGrainSpeed = 0.1
	latentGrainBeat  = 1.2
	latentMeshSpeed  = 0.3
	latentMeshBeat   = 2.0
	latentDistortion = 0.8
	latentSwirl      = 0.1
)

// latentTune is how the listener has set 隐现 out (settings.Latent). Each
// of its sliders is from 0 to 1 and at the middle Folia's own, its least
// at the left and its most at the right (tuneAt); Layers is 0 for both
// layers, 1 the grain alone, 2 the mesh alone; BassPx makes the pixels
// smaller with the bass, as Folia's are; Loose leaves them unaligned with
// the display's.
type latentTune struct {
	Layers     int     `json:"layers"`
	Px         float64 `json:"px"`
	Opacity    float64 `json:"opacity"`
	BassPx     bool    `json:"bassPx,omitempty"`
	Loose      bool    `json:"loose,omitempty"`
	GrainSpeed float64 `json:"grainSpeed"`
	GrainBeat  float64 `json:"grainBeat"`
	MeshSpeed  float64 `json:"meshSpeed"`
	MeshBeat   float64 `json:"meshBeat"`
	Distortion float64 `json:"distortion"`
	Swirl      float64 `json:"swirl"`
	Over       float64 `json:"over"`
}

// defaultLatentTune is 隐现 as Folia sets it out, with its pixels aligned.
func defaultLatentTune() latentTune {
	return latentTune{Px: 0.5, Opacity: 0.5, GrainSpeed: 0.5, GrainBeat: 0.5, MeshSpeed: 0.5, MeshBeat: 0.5, Distortion: 0.5, Swirl: 0.5, Over: 0.5}
}

// UnmarshalJSON reads a tune over the default, so that a slider added
// later starts at its middle, not at its least.
func (t *latentTune) UnmarshalJSON(b []byte) error {
	type plain latentTune
	p := plain(defaultLatentTune())
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*t = latentTune(p)
	return nil
}

// tuneAt is the value a slider at v, from 0 to 1, stands for: lo at 0, mid
// at the middle and hi at 1, along a straight line on each side.
func tuneAt(v, lo, mid, hi float64) float64 {
	v = min(max(v, 0), 1)
	if v < 0.5 {
		return lo + (mid-lo)*v/0.5
	}
	return mid + (hi-mid)*(v-0.5)/0.5
}

// The values the tune's sliders stand for. The veil goes no further than
// leaves the colors under it; the beat's speeds as far as twice Folia's.
func (t latentTune) px() float64         { return tuneAt(t.Px, 1, latentPx, 8) }
func (t latentTune) opacity() float64    { return tuneAt(t.Opacity, 0, latentOpacity, 1) }
func (t latentTune) grainSpeed() float64 { return tuneAt(t.GrainSpeed, 0, latentGrainSpeed, 0.6) }
func (t latentTune) grainBeat() float64  { return tuneAt(t.GrainBeat, 0, latentGrainBeat, 2.4) }
func (t latentTune) meshSpeed() float64  { return tuneAt(t.MeshSpeed, 0, latentMeshSpeed, 1.2) }
func (t latentTune) meshBeat() float64   { return tuneAt(t.MeshBeat, 0, latentMeshBeat, 4) }
func (t latentTune) distortion() float64 { return tuneAt(t.Distortion, 0, latentDistortion, 2) }
func (t latentTune) swirl() float64      { return tuneAt(t.Swirl, 0, latentSwirl, 1) }
func (t latentTune) over() float64       { return tuneAt(t.Over, 0, latentOver, 0.8) }

// latentColors returns the scene's colors for a cover of tint whose
// colors are pal (coverPalette's, or none): its ground; the mesh's six,
// four of the cover's and the ground and a lighter one; and the band's
// two, behind a shade of the ground, which soft light lays over the mesh
// a little darker, and in front the cover's most vivid color, which lays
// it a little lighter. Each is the hue of one of the cover's, made as
// light as its place asks, as the silk's are. Folia's band in front is
// the cover's color as it is, and behind it the theme's ground: here the
// front is no brighter than lyrics read over, and the back no darker than
// keeps the cover's colors in the mesh (the user's screen, 2026-12-06).
func latentColors(tint ui.Color, pal []ui.Color) (bg, back, front ui.Color, mesh [6]ui.Color) {
	gh, gs, more := coverColors(tint, pal, 4)
	ground := hsvColor(gh, min(gs, 0.75), 1)
	bg = silkTone(ground, 0.05)
	back = silkTone(ground, 0.18)
	tones := [4]float64{0.3, 0.22, 0.34, 0.18}
	for i := range 4 {
		mesh[i] = silkTone(more[i], tones[i])
	}
	mesh[4] = silkTone(ground, 0.1)
	mesh[5] = silkTone(more[2].Mix(ui.RGB(255, 255, 255), 0.2), 0.4)
	// The band: the first of the cover's colors, as coverPalette ranks
	// them, that has color, else the most colorful; bright in its own hue.
	vivid, vs := more[0], -1.0
	for _, c := range more {
		_, s, _ := hsv(float64(c.R)/255, float64(c.G)/255, float64(c.B)/255)
		if s >= 0.3 {
			vivid, vs = c, s
			break
		}
		if s > vs {
			vivid, vs = c, s
		}
	}
	h, _, _ := hsv(float64(vivid.R)/255, float64(vivid.G)/255, float64(vivid.B)/255)
	if vs < 0.12 {
		front = ui.RGB(180, 180, 180)
	} else {
		front = hsvColor(h, min(max(vs, 0.45), 0.6), 0.72)
	}
	return bg, back, front, mesh
}

// latentState is the music as the scene takes it, Folia's way: the low
// end, the middle and the whole, eased; a pulse at each onset, where the
// sound grows louder at once; and the two layers' times, which flow
// faster on the pulse and then slow again.
type latentState struct {
	grain, mesh   float64
	power, bass   float32
	mid, speed    float32
	pulse, energy float32
}

// latentEase moves c toward t as Folia's frame does at 60 frames a
// second by a, for dt seconds at any rate.
func latentEase(c, t, a, dt float32) float32 {
	return c + (t-c)*(1-float32(math.Pow(float64(1-a), float64(dt*60))))
}

// step moves the scene dt seconds on, the drift going at going (1
// playing, 0 paused, between as it eases), with the levels lv of what
// plays, if live; lite, the interface's motion pared down or off, flows at
// the still speeds and does not take the music. The speeds are tune's.
func (ls *latentState) step(dt, going float64, lv [player.Bands]float32, live, lite bool, tune latentTune) {
	mean := func(from, to int) float32 {
		if !live || lite {
			return 0
		}
		var s float32
		for _, v := range lv[from:to] {
			s += v
		}
		return min(1, s/float32(to-from))
	}
	bass, lowMid, mid, vocal, treble := mean(0, 6), mean(6, 10), mean(10, 15), mean(15, 19), mean(19, player.Bands)
	energy := float32(math.Pow(float64(bass*0.22+lowMid*0.18+mid*0.22+vocal*0.28+treble*0.1), 0.55))
	fdt := float32(dt)
	ls.power = latentEase(ls.power, mean(0, player.Bands), 0.12, fdt)
	ls.bass = latentEase(ls.bass, bass, 0.16, fdt)
	ls.mid = latentEase(ls.mid, max(mid, vocal), 0.13, fdt)
	ls.pulse = max(ls.pulse*float32(math.Pow(0.84, float64(fdt*60))), min(1, max(0, (energy-ls.energy)*7)))
	ls.energy = energy
	target := min(1, energy*0.42+ls.pulse*0.85)
	rate := float32(0.14)
	if target > ls.speed {
		rate = 0.42
	}
	ls.speed = latentEase(ls.speed, target, rate, fdt)
	// Paused, it glides to a stop with the drift, as the other scenes do.
	flow := func(still, beat float64) float64 {
		return min(max(2, beat), still+(beat-still)*float64(ls.speed)) * going
	}
	ls.grain += dt * flow(tune.grainSpeed(), tune.grainBeat())
	ls.mesh += dt * flow(tune.meshSpeed(), tune.meshBeat())
}

// latentInput is what the scene is given besides the scenes' own: the
// cover's colors, the music as it takes it, the mesh painted at half size
// (nil to paint it in the same pass), whether to lay the grain over it
// (not on the CPU), and the display's pixels a DIP. None, for a picture
// of it (its card, a test), paints a moment of it in tint's colors.
type latentInput struct {
	palette []ui.Color
	state   latentState
	mesh    *ui.Canvas
	grain   bool
	scale   float32
	tune    latentTune
	// picture says it is a picture of the scene, smaller than a window,
	// whose band is drawn as a window's would be, shrunk to its width: a
	// card's would otherwise catch a sliver of it, not the band.
	picture bool
}

// latentWindow is the width, in DIPs, of the window a picture of the
// scene shows its band as in.
const latentWindow = 1100

// latentPicture is the moment of the scene a picture of it shows, at
// drift seconds with the low end at bass, as tune sets it out: its layers
// at the speeds it sets, each as far on as Folia's would be at twice as
// many seconds as its own speed is of Folia's, so a picture of the
// default shows what it did.
func latentPicture(drift, bass float32, tune latentTune) *latentInput {
	d := float64(drift)
	return &latentInput{
		state: latentState{
			grain: d * 0.5 * tune.grainSpeed() / latentGrainSpeed,
			mesh:  d * 0.9 * tune.meshSpeed() / latentMeshSpeed,
			power: bass, bass: bass, mid: bass * 0.6,
		},
		grain: true, scale: 1, picture: true, tune: tune,
	}
}

// latentMeshUniformsOf returns the uniforms the mesh takes.
func latentMeshUniformsOf(in *latentInput, mesh [6]ui.Color) map[string]any {
	ls := &in.state
	return map[string]any{
		"MeshTime": float32(ls.mesh), "MeshZoom": 1.025 + 0.018*ls.power,
		"Distortion": float32(in.tune.distortion()) + 0.62*ls.power, "Swirl": float32(in.tune.swirl()) + 0.38*ls.mid,
		"Sat": 1.04 + 0.34*ls.mid, "Bri": 0.94 + 0.16*ls.power,
		"C0": mesh[0], "C1": mesh[1], "C2": mesh[2], "C3": mesh[3], "C4": mesh[4], "C5": mesh[5],
	}
}

// drawLatentMesh paints the mesh alone, for a cover of tint, in r.
func drawLatentMesh(p *ui.Painter, r ui.Rect, tint ui.Color, in *latentInput) {
	_, _, _, mesh := latentColors(tint, in.palette)
	latentMeshShader().Draw(p, r, shader.Options{Uniforms: latentMeshUniformsOf(in, mesh)})
}

// drawLatent paints the scene for a cover of tint in r, whose units are
// in.scale of a DIP.
func drawLatent(p *ui.Painter, r ui.Rect, tint ui.Color, in *latentInput) {
	bg, back, front, mesh := latentColors(tint, in.palette)
	u := latentMeshUniformsOf(in, mesh)
	ls := &in.state
	u["Time"] = float32(ls.grain)
	t := in.tune
	px := t.px()
	if t.BassPx {
		px = max(0.5, px-float64(ls.bass)*px*0.34)
	}
	u["Px"] = float32(px)
	u["Scale"] = max(in.scale, 0.25)
	zoom := 1.015 + 0.025*ls.bass
	if in.picture {
		zoom *= min(1, r.W/max(in.scale, 0.25)/latentWindow)
	}
	u["GrainZoom"] = zoom
	// The bass lays it on more, as Folia's does: a little over a quarter
	// as much again at the most, none where there is none.
	op := t.opacity()
	u["Opacity"] = float32(min(1, op*(1+0.45*float64(ls.bass))))
	u["Over"] = float32(t.over())
	u["Back"], u["Front"], u["Bg"] = back, front, bg
	o := shader.Options{Uniforms: u}
	u["Grain"], u["Split"], u["Snap"] = float32(0), float32(0), float32(1)
	if t.Loose {
		u["Snap"] = float32(0)
	}
	mode := t.Layers
	if in.grain {
		u["Grain"] = float32(1)
	} else {
		// The CPU has no grain to paint: the mesh, whatever the tune.
		mode = 2
	}
	u["Mode"] = float32(mode)
	if in.mesh != nil {
		u["Split"] = float32(1)
		o.Images[0] = in.mesh.Bitmap()
	}
	latentShader().Draw(p, r, o)
}

// latentTune is 隐现 as the listener has set it out, while they have.
func (s settings) latentTune() latentTune {
	if s.Latent == nil || !s.LatentTuned {
		return defaultLatentTune()
	}
	return *s.Latent
}
