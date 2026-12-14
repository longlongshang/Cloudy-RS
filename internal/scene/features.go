package scene

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"netease-music-mygo/internal/lyrics"
)

// Energy scales the 90th percentile of the short-term loudness. With
// fewer than twenty values above the floor it returns NaN and false.
func Energy(curve []float32) (float64, bool) {
	values := make([]float32, 0, len(curve))
	for _, v := range curve {
		if v > -70 {
			values = append(values, v)
		}
	}
	if len(values) < 20 {
		return math.NaN(), false
	}
	slices.Sort(values)
	s90 := float64(values[len(values)*9/10])
	return clamp((s90+13)/8.5, 0, 1), true
}

const coverSide = 64

// CoverOf measures the cover after averaging it into a 64 by 64 RGB grid.
func CoverOf(img image.Image) Cover {
	if img == nil || img.Bounds().Empty() {
		return Cover{}
	}
	bounds := img.Bounds()
	var light, saturation, warm, edges float64
	var luminance [coverSide * coverSide]float32
	var seen [4096]bool
	bins := 0
	for i := range luminance {
		r8, g8, b8 := boxRGB(img, bounds, i%coverSide, i/coverSide)
		r, g, b := float64(r8)/255, float64(g8)/255, float64(b8)/255
		hi, lo := max(r, g, b), min(r, g, b)
		luminance[i] = float32(0.2126*r + 0.7152*g + 0.0722*b)
		light += float64(luminance[i])
		if hi > 0 {
			saturation += (hi - lo) / hi
		}
		warm += r - b
		bin := int(r8>>4)<<8 | int(g8>>4)<<4 | int(b8>>4)
		if !seen[bin] {
			seen[bin] = true
			bins++
		}
	}
	for y := range coverSide - 1 {
		for x := range coverSide - 1 {
			i := y*coverSide + x
			v := float64(luminance[i])
			edges += math.Abs(v-float64(luminance[i+1])) + math.Abs(v-float64(luminance[i+coverSide]))
		}
	}
	const pixels = coverSide * coverSide
	edge := edges / ((coverSide - 1) * (coverSide - 1))
	photo := clamp(0.55*clamp(float64(bins)/900, 0, 1)+0.45*clamp(edge/0.12, 0, 1), 0, 1)
	round := func(v float64) float64 { return math.Round(v*1000) / 1000 }
	return Cover{
		L:     round(light / pixels),
		S:     round(saturation / pixels),
		Warm:  round(clamp(warm/pixels*3, -1, 1)),
		Photo: round(photo),
	}
}

// boxRGB averages source pixels by how much of the destination box
// they cover, using units of 1/64 of a source pixel.
func boxRGB(img image.Image, bounds image.Rectangle, x, y int) (r, g, b uint8) {
	w, h := bounds.Dx(), bounds.Dy()
	left, right := x*w, (x+1)*w
	top, bottom := y*h, (y+1)*h
	var red, green, blue float64
	for sy := top / coverSide; sy*coverSide < bottom; sy++ {
		dy := min(bottom, (sy+1)*coverSide) - max(top, sy*coverSide)
		for sx := left / coverSide; sx*coverSide < right; sx++ {
			dx := min(right, (sx+1)*coverSide) - max(left, sx*coverSide)
			p := color.NRGBA64Model.Convert(img.At(bounds.Min.X+sx, bounds.Min.Y+sy)).(color.NRGBA64)
			weight := float64(dx * dy)
			red += float64(p.R) * weight
			green += float64(p.G) * weight
			blue += float64(p.B) * weight
		}
	}
	area := float64(w) * float64(h)
	rgb8 := func(v float64) uint8 { return uint8(math.Round(v / (area * 257))) }
	return rgb8(red), rgb8(green), rgb8(blue)
}

var (
	lyricBrackets = regexp.MustCompile(`\[[^\]]*\]`)
	lyricCredit   = regexp.MustCompile(`^(作词|作曲|编曲|制作|词|曲)`)
	lyricCJK      = regexp.MustCompile(`[\x{3040}-\x{30FF}\x{3400}-\x{9FFF}]`)
	lyricWords    = regexp.MustCompile(`[A-Za-z']+`)
)

// Density counts the sung characters and words against the time between
// lines, up to eight seconds per gap and six seconds for the last line.
func Density(lines []lyrics.Line) float64 {
	var sung []lyrics.Line
	for _, line := range lines {
		txt := strings.TrimSpace(lyricBrackets.ReplaceAllString(line.Text, ""))
		if line.At >= lyrics.Untimed || txt == "" || (len(sung) < 14 && strings.ContainsAny(txt, ":：")) || lyricCredit.MatchString(txt) {
			continue
		}
		sung = append(sung, lyrics.Line{At: line.At, Text: txt})
	}
	if len(sung) < 6 {
		return 0
	}
	slices.SortStableFunc(sung, func(a, b lyrics.Line) int { return cmp.Compare(a.At, b.At) })
	var units, span float64
	for i, line := range sung {
		gap := 6 * time.Second
		if i+1 < len(sung) {
			gap = min(8*time.Second, sung[i+1].At-line.At)
		}
		span += gap.Seconds()
		units += float64(len(lyricCJK.FindAllStringIndex(line.Text, -1))) + 1.4*float64(len(lyricWords.FindAllStringIndex(line.Text, -1)))
	}
	return clamp(units/span/4.5, 0, 1)
}

// Wiki reads the style, mood and tempo facts, with zero for an unknown BPM.
func Wiki(facts map[string][]string) (styles, moods []string, bpm float64) {
	styles, moods = facts["曲风"], facts["推荐标签"]
	if values := facts["BPM"]; len(values) > 0 {
		if v, err := strconv.ParseFloat(strings.TrimSpace(values[0]), 64); err == nil && v >= 40 && v <= 240 {
			bpm = v
		}
	}
	return styles, moods, bpm
}

// Instrumental reports whether the wiki lists the song as 纯音乐.
func Instrumental(facts map[string][]string) bool {
	languages := facts["语种"]
	return len(languages) > 0 && languages[0] == "纯音乐"
}
