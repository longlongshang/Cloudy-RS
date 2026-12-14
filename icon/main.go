// Command icon draws Cloudy's icons from the shape and colours in
// internal/cloudmark (the C with a cloud in it, 2026-12-09):
//
//   - resources/icon.png, the icon of Windows, Linux and older macOS, on
//     the 944 of 1024 macOS icons keep; resources/icon-dev.png, the warm
//     one, for builds that are not the release;
//   - icon/AppIcon.icon/Assets/cloudy.png, the art full bleed, for the Icon
//     Composer document of macOS 26;
//   - internal/app/brand: icon-<look>.png for every look the settings offer
//     and the warm ones (the about card, the start, the window's icon);
//   - internal/app/tray: the C alone, black and white for the notification
//     area as the taskbar is light or dark, and black as the menu bar's
//     template on macOS;
//   - website/public: icon.png and favicon.png.
//
// Every size is the same drawing scaled: the small ones too (24 px looks
// like 36 px, as the owner asked).
//
// Run it from the repository root: go run ./icon
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strconv"

	"netease-music-mygo/internal/cloudmark"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func save(name string, img image.Image) {
	f, err := os.Create(name)
	must(err)
	must(png.Encode(f, img))
	must(f.Close())
	fmt.Println(name)
}

func hex(s string) [3]float64 {
	v, err := strconv.ParseUint(s[1:], 16, 32)
	must(err)
	return [3]float64{float64(v >> 16), float64(v >> 8 & 255), float64(v & 255)}
}

// paint is the colour of stops at t, 0 to 1, in sRGB as the design was.
func paint(stops []string, t float64) [3]float64 {
	if len(stops) == 1 {
		return hex(stops[0])
	}
	f := t * float64(len(stops)-1)
	i := min(int(f), len(stops)-2)
	a, b, k := hex(stops[i]), hex(stops[i+1]), f-float64(i)
	return [3]float64{a[0] + (b[0]-a[0])*k, a[1] + (b[1]-a[1])*k, a[2] + (b[2]-a[2])*k}
}

// icon draws a look at size, the design placed by at; full bleed fills
// the whole square with the tile's colours instead of its rounded square.
func icon(l cloudmark.Look, size int, at cloudmark.Place, fullBleed bool) *image.NRGBA {
	tile := cloudmark.Cover(cloudmark.Tile(), size, at)
	mark := cloudmark.Cover(cloudmark.Mark(), size, at)
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	// The gradients run over their boxes: the tile's square, the disc's.
	tb := [4]float64{cloudmark.TileX, cloudmark.TileX, cloudmark.TileW, cloudmark.TileW}
	mb := [4]float64{cloudmark.CX - cloudmark.R, cloudmark.CY - cloudmark.R, 2 * cloudmark.R, 2 * cloudmark.R}
	for y := range size {
		for x := range size {
			u, v := (float64(x)+.5-at.OffX)/at.Scale, (float64(y)+.5-at.OffY)/at.Scale
			ta := float64(tile.AlphaAt(x, y).A) / 255
			if fullBleed {
				ta = 1
			}
			ma := float64(mark.AlphaAt(x, y).A) / 255
			if ta == 0 && ma == 0 {
				continue
			}
			tc := paint(l.Tile, cloudmark.GradientAt(u, v, tb[0], tb[1], tb[2], tb[3]))
			mc := paint(l.Mark, cloudmark.GradientAt(u, v, mb[0], mb[1], mb[2], mb[3]))
			// The mark over the tile.
			a := ma + ta*(1-ma)
			var c [3]float64
			for i := range c {
				c[i] = (mc[i]*ma + tc[i]*ta*(1-ma)) / a
			}
			out.SetNRGBA(x, y, color.NRGBA{uint8(c[0] + .5), uint8(c[1] + .5), uint8(c[2] + .5), uint8(a*255 + .5)})
		}
	}
	return out
}

// glyph is the C alone in one colour, filling size but for pad pixels.
func glyph(size int, pad float64, c color.NRGBA) *image.NRGBA {
	s := (float64(size) - 2*pad) / (2 * cloudmark.R)
	at := cloudmark.Place{Scale: s, OffX: float64(size)/2 - cloudmark.CX*s, OffY: float64(size)/2 - cloudmark.CY*s}
	m := cloudmark.Cover(cloudmark.Mark(), size, at)
	out := image.NewNRGBA(m.Bounds())
	for i, a := range m.Pix {
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = c.R, c.G, c.B, uint8(int(a)*int(c.A)/255)
	}
	return out
}

func main() {
	big := icon(cloudmark.Gradient, 1024, cloudmark.OnGrid(1024, 944), false)
	save("resources/icon.png", big)
	save("resources/icon-dev.png", icon(cloudmark.Test, 1024, cloudmark.OnGrid(1024, 944), false))
	save("website/public/icon.png", big)
	save("website/public/favicon.png", icon(cloudmark.Gradient, 128, cloudmark.OnGrid(128, 128), false))
	bleed := 1024 / cloudmark.TileW
	save("icon/AppIcon.icon/Assets/cloudy.png", icon(cloudmark.Gradient, 1024, cloudmark.Place{Scale: bleed, OffX: -cloudmark.TileX * bleed, OffY: -cloudmark.TileX * bleed}, true))

	for name, l := range map[string]cloudmark.Look{
		"gradient": cloudmark.Gradient, "gradient-dark": cloudmark.GradientDark,
		"solid": cloudmark.Solid, "solid-dark": cloudmark.SolidDark,
		"test": cloudmark.Test, "test-dark": cloudmark.TestDark,
	} {
		save("internal/app/brand/icon-"+name+".png", icon(l, 512, cloudmark.OnGrid(512, 472), false))
	}

	black, white := color.NRGBA{0x1b, 0x1b, 0x1f, 255}, color.NRGBA{255, 255, 255, 255}
	save("internal/app/tray/tray-light.png", glyph(64, 3, black))
	save("internal/app/tray/tray-dark.png", glyph(64, 3, white))
	save("internal/app/tray/tray-template.png", glyph(36, 2, color.NRGBA{0, 0, 0, 255}))

}
