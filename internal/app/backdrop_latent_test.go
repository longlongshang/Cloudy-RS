package app

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/player"
)

// latentRun steps a latentState for secs seconds at fps frames a second,
// the music beating at bpm (0 for silence), and returns it.
func latentRun(secs float64, fps int, bpm float64, going float64, lite bool) latentState {
	var ls latentState
	dt := 1 / float64(fps)
	for i := range int(secs * float64(fps)) {
		var lv [player.Bands]float32
		live := bpm > 0
		if live {
			t := float64(i) * dt
			ph := math.Mod(t*bpm/60, 1)
			kick := float32(math.Exp(-ph * 7))
			for b := range lv {
				lv[b] = 0.3
			}
			for b := range 6 {
				lv[b] = 0.25 + 0.6*kick
			}
		}
		ls.step(dt, going, lv, live, lite, defaultLatentTune())
	}
	return ls
}

// The layers flow at Folia's still speeds in silence, faster with the
// beats, stop paused, and pared down flow at the still speeds whatever
// plays.
func TestLatentFlowsWithTheBeat(t *testing.T) {
	quiet := latentRun(10, 30, 0, 1, false)
	if math.Abs(quiet.grain-10*latentGrainSpeed) > 1e-6 || math.Abs(quiet.mesh-10*latentMeshSpeed) > 1e-6 {
		t.Errorf("silence: grain %.3f mesh %.3f, want %.3f %.3f", quiet.grain, quiet.mesh, 10*latentGrainSpeed, 10*latentMeshSpeed)
	}
	loud := latentRun(10, 30, 120, 1, false)
	if loud.grain < quiet.grain*2 || loud.mesh < quiet.mesh*2 {
		t.Errorf("beats: grain %.3f mesh %.3f, no faster than silence's %.3f %.3f", loud.grain, loud.mesh, quiet.grain, quiet.mesh)
	}
	if loud.grain > 10*2 || loud.mesh > 10*2 {
		t.Errorf("beats: grain %.3f mesh %.3f past the cap of 2", loud.grain, loud.mesh)
	}
	if paused := latentRun(10, 30, 120, 0, false); paused.grain != 0 || paused.mesh != 0 {
		t.Errorf("paused: grain %.3f mesh %.3f", paused.grain, paused.mesh)
	}
	lite := latentRun(10, 30, 120, 1, true)
	if math.Abs(lite.grain-quiet.grain) > 1e-6 || lite.bass != 0 || lite.power != 0 {
		t.Errorf("pared down: grain %.3f bass %.3f power %.3f, want the still flow and no music", lite.grain, lite.bass, lite.power)
	}
}

// The music moves it alike at 30 and at 60 frames a second.
func TestLatentFlowsAtAnyFrameRate(t *testing.T) {
	a, b := latentRun(8, 30, 120, 1, false), latentRun(8, 60, 120, 1, false)
	if d := math.Abs(a.grain-b.grain) / b.grain; d > 0.15 {
		t.Errorf("grain %.3f at 30 fps, %.3f at 60", a.grain, b.grain)
	}
	if d := math.Abs(float64(a.bass-b.bass)) + math.Abs(float64(a.power-b.power)); d > 0.05 {
		t.Errorf("eased levels part: bass %.3f/%.3f power %.3f/%.3f", a.bass, b.bass, a.power, b.power)
	}
}

// The ground is deep enough for white to read over, whatever the cover;
// the band's front is a bright color of the cover's own, or a light gray
// for a gray cover.
func TestLatentColors(t *testing.T) {
	covers := [][]ui.Color{
		nil,
		{ui.RGB(200, 200, 190), ui.RGB(40, 160, 170), ui.RGB(140, 30, 30)},
		{ui.RGB(120, 120, 120), ui.RGB(60, 60, 60)},
	}
	for i, pal := range covers {
		bg, _, front, mesh := latentColors(ui.RGB(40, 90, 220), pal)
		if l := luminance(bg); l > 0.08 {
			t.Errorf("cover %d: ground luminance %.3f", i, l)
		}
		for j, c := range mesh {
			if l := luminance(c); l > 0.45 {
				t.Errorf("cover %d: mesh color %d luminance %.3f", i, j, l)
			}
		}
		if l := luminance(front); l < 0.2 {
			t.Errorf("cover %d: front luminance %.3f, too dark to light the band", i, l)
		}
	}
	// The vivid teal of the second cover lights the band, not its pale ground.
	_, _, front, _ := latentColors(ui.RGB(40, 90, 220), covers[1])
	if h, s, _ := hsv(float64(front.R)/255, float64(front.G)/255, float64(front.B)/255); h < 160 || h > 200 || s < 0.5 {
		t.Errorf("front %v: hue %.0f saturation %.2f, not the cover's teal", front, h, s)
	}
}

// The grain's pixels are a whole number of the display's at 150%: each
// row of them repeats in runs of whole pixels, never one wide and one
// narrow by turns.
func TestLatentGrainWholePixels(t *testing.T) {
	const w, h = 240, 120
	in := latentPicture(6.4, 0, defaultLatentTune())
	in.scale = 1.5
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
			drawLatent(p, r, ui.RGB(40, 160, 170), in)
		})
	}, w, h)
	tt.Frame()
	img := tt.Image()
	// 2.5 DIPs at 150% are 3.75 pixels, made 4: every run of one color
	// along a row, but at the picture's edges, is a multiple of 4.
	px := int(math.Floor(latentPx*1.5 + 0.5))
	b := img.Bounds()
	bad := 0
	for y := b.Min.Y; y < b.Max.Y; y += 7 {
		run := 1
		for x := b.Min.X + 1; x < b.Max.X; x++ {
			r0, g0, b0, _ := img.At(x-1, y).RGBA()
			r1, g1, b1, _ := img.At(x, y).RGBA()
			jump := absDiff(r0, r1)+absDiff(g0, g1)+absDiff(b0, b1) > 0x1800
			if !jump {
				run++
				continue
			}
			if run%px != 0 && x-run > b.Min.X {
				bad++
			}
			run = 1
		}
	}
	if bad > 6 {
		t.Errorf("%d runs of the grain are not whole cells of %d pixels", bad, px)
	}
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// Each slider of the tune at its middle is Folia's own, at its ends its
// least and most; a tune saved before a slider was added reads that
// slider at its middle.
func TestLatentTune(t *testing.T) {
	d := defaultLatentTune()
	want := map[string][2]float64{
		"px": {d.px(), latentPx}, "opacity": {d.opacity(), latentOpacity}, "over": {d.over(), latentOver},
		"grain speed": {d.grainSpeed(), latentGrainSpeed}, "grain beat": {d.grainBeat(), latentGrainBeat},
		"mesh speed": {d.meshSpeed(), latentMeshSpeed}, "mesh beat": {d.meshBeat(), latentMeshBeat},
		"distortion": {d.distortion(), latentDistortion}, "swirl": {d.swirl(), latentSwirl},
	}
	for name, v := range want {
		if math.Abs(v[0]-v[1]) > 1e-9 {
			t.Errorf("%s at the middle: %.3f, want Folia's %.3f", name, v[0], v[1])
		}
	}
	if got := tuneAt(0, 1, 2.5, 8); got != 1 {
		t.Errorf("least: %.2f", got)
	}
	if got := tuneAt(1, 1, 2.5, 8); got != 8 {
		t.Errorf("most: %.2f", got)
	}
	var s settings
	if err := json.Unmarshal([]byte(`{"latent":{"px":1,"bassPx":true},"latentTuned":true}`), &s); err != nil {
		t.Fatal(err)
	}
	tune := s.latentTune()
	if tune.Px != 1 || !tune.BassPx || tune.Swirl != 0.5 || tune.Over != 0.5 || tune.Loose {
		t.Errorf("read over the default: %+v", tune)
	}
	s.LatentTuned = false
	if s.latentTune() != d {
		t.Errorf("turned off: %+v, want the default", s.latentTune())
	}
	if (settings{}).latentTune() != d {
		t.Errorf("unset: %+v, want the default", (settings{}).latentTune())
	}
}

// The speeds the listener sets are the ones it flows at: twice the still
// speed flows twice as far in silence, none stands still.
func TestLatentFlowsAtTheTunedSpeed(t *testing.T) {
	run := func(tune latentTune) latentState {
		var ls latentState
		var lv [player.Bands]float32
		for range 300 {
			ls.step(1.0/30, 1, lv, false, false, tune)
		}
		return ls
	}
	base := run(defaultLatentTune())
	fast := defaultLatentTune()
	fast.GrainSpeed, fast.MeshSpeed = 1, 1
	f := run(fast)
	if f.grain < base.grain*2 || f.mesh < base.mesh*2 {
		t.Errorf("faster: grain %.3f mesh %.3f, default %.3f %.3f", f.grain, f.mesh, base.grain, base.mesh)
	}
	still := defaultLatentTune()
	still.GrainSpeed, still.MeshSpeed = 0, 0
	if s := run(still); s.grain != 0 || s.mesh != 0 {
		t.Errorf("stopped: grain %.3f mesh %.3f", s.grain, s.mesh)
	}
}

// Each choice of the layers paints its own picture: the grain alone has
// no mesh under it, the mesh alone no grain over it.
func TestLatentLayers(t *testing.T) {
	const w, h = 160, 90
	paint := func(layers int) []byte {
		tune := defaultLatentTune()
		tune.Layers = layers
		in := latentPicture(6.4, 0.3, tune)
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
				drawLatent(p, r, ui.RGB(40, 160, 170), in)
			})
		}, w, h)
		tt.Frame()
		img := tt.Image()
		var out []byte
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y += 3 {
			for x := b.Min.X; x < b.Max.X; x += 3 {
				r, g, bl, _ := img.At(x, y).RGBA()
				out = append(out, byte(r>>8), byte(g>>8), byte(bl>>8))
			}
		}
		return out
	}
	both, grain, mesh := paint(0), paint(1), paint(2)
	if bytes.Equal(both, grain) || bytes.Equal(both, mesh) || bytes.Equal(grain, mesh) {
		t.Errorf("the layers' pictures are not each their own")
	}
}

// Now Playing in small stays at the top of 播放页 once it is scrolled past
// where it stands, not before, nor on another page or a search's.
func TestPreviewPinsScrolledPast(t *testing.T) {
	a := newTestApp()
	v := &a.settingsView
	v.tab = settingsNowPlaying
	a.placePreview(ui.Rect{Y: 120})
	v.scroll[settingsNowPlaying].Y = 80
	if a.previewPinned() {
		t.Errorf("pinned before it is reached")
	}
	v.scroll[settingsNowPlaying].Y = 200
	if !a.previewPinned() {
		t.Errorf("not pinned scrolled past")
	}
	v.query = "微光"
	if a.previewPinned() {
		t.Errorf("pinned over a search")
	}
	v.query = ""
	v.tab = settingsLyrics
	if a.previewPinned() {
		t.Errorf("pinned on another page")
	}
}
