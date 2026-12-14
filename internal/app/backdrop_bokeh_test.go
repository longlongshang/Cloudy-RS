package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The bokeh's lights are where the numbers worked out on the CPU put
// them, not where a hash of a sine in the shader does: that hash came out
// otherwise on another GPU or in software, and a frame drawn there showed
// every light elsewhere for a moment (#470).
func TestBokehLightsFromTheCPU(t *testing.T) {
	lights := bokehLights()
	if len(lights) != 4*28 {
		t.Fatalf("%d numbers, want %d", len(lights), 4*28)
	}
	seen := map[float32]bool{}
	for i, v := range lights {
		if v < 0 || v >= 1 {
			t.Errorf("number %d is %v, not in [0, 1)", i, v)
		}
		seen[v] = true
	}
	if len(seen) < len(lights)-2 {
		t.Errorf("only %d numbers of %d differ", len(seen), len(lights))
	}
	again := bokehLights()
	for i := range lights {
		if again[i] != lights[i] {
			t.Fatalf("number %d is %v, then %v", i, lights[i], again[i])
		}
	}

	paint := func(lights []float32) *image.RGBA {
		sc := backdropSceneOf("bokeh")
		was := sc.lights
		sc.lights = func() []float32 { return lights }
		defer func() { sc.lights = was }()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
				drawScene(p, r, "bokeh", ui.RGB(120, 120, 130), 5, 0.3)
			})
		}, 120, 80)
		tt.Frame()
		return tt.Image()
	}
	moved := append([]float32(nil), lights...)
	for i := 0; i < len(moved); i += 4 {
		moved[i] = 1 - moved[i] // each light across the picture
	}
	a, b := paint(lights), paint(moved)
	var diff int
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		diff += max(d, -d)
	}
	if diff < len(a.Pix)/50 {
		t.Errorf("the lights moved and the picture hardly changed (%d over %d values): the shader does not take them", diff, len(a.Pix))
	}
}
