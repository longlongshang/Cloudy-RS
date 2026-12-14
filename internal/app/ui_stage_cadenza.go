package app

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// 心象 is Folia's cadenza (#511): a line scattered into a cloud about one
// word, its hero, set larger in the middle, the others each in the
// nearest free place to where the line would set it. A word swells and
// takes the accent as it is sung, glowing, letter by letter in a spaced
// language, and with a ring about it in a chorus; sung, it settles back
// and drifts outwards. Folia eases each word towards where it should be
// frame by frame; here the same easing is worked out from where playback
// is, so seeking shows the frame playing would, as on the other styles.

// cadenzaLead is how long before its word a word starts to come in.
const cadenzaLead = 180 * time.Millisecond

// cadenzaPlace is where a word of a line rests on 心象: its middle, from
// the middle of the cloud; the size of its text at the line's size; its
// own scale, larger for the hero; and how far it drifts and turns, in
// degrees, once sung.
type cadenzaPlace struct {
	x, y, w, h float32
	scale      float32
	hero       bool
	dx, dy     float32
	turn       float32
}

// cadenzaLayout is a line laid out on 心象 at size f; box is what its
// words take when each is at its largest, from the middle of the cloud;
// crowded says a word found no place clear of the others.
type cadenzaLayout struct {
	f       float32
	places  []cadenzaPlace
	box     ui.Rect
	crowded bool
}

// cadenzaKey tells one layout from another: the line, as lyrics replaced
// in place (the listener's own, say) give another, its words, the fonts
// set, and the room.
type cadenzaKey struct {
	line        *lyrics.Line
	words       int
	fonts       string
	width, room float32
}

// cadenzaState keeps the last lines laid out, the costly part of the
// style, and the choruses of the song playing, as its lyrics give them.
type cadenzaState struct {
	layouts []cadenzaKeyed

	song   int64
	first  *lyrics.Line
	nLines int
	marked bool
	chorus []netease.Chorus
}

type cadenzaKeyed struct {
	key    cadenzaKey
	layout *cadenzaLayout
}

// cadenzaSize is the size of l's words on a stage w wide, as Folia sizes
// them: smaller as the line is longer.
func cadenzaSize(w float32, l *lyrics.Line) float32 {
	f := min(94, max(34, w*0.086))
	if n := wordsLength(l.Words); n > 12 {
		f -= min(float32(n-12)*1.8, 34)
	}
	if n := len(l.Words); n > 7 {
		f -= min(float32(n-7)*1.5, 18)
	}
	return min(132, max(24, min(104, max(28, f))*1.12))
}

// isCJK says text has a character of Chinese, Japanese or Korean.
func isCJK(text string) bool {
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

// cadenzaPlaces lays out words, of a line starting at seed milliseconds,
// at size f in rows at most wide across, measure giving the size of a
// text: first as rows would set them, then the hero in the middle and the
// rest each moved to the nearest place clear of those set before it,
// searched in widening rings, as Folia's buildWordPlacements does, as far
// as spread times Folia's reach.
func cadenzaPlaces(measure func(string) (float32, float32), words []lyrics.Word, seed float64, f, wide, spread float32) cadenzaLayout {
	n := len(words)
	texts := make([]string, n)
	widths, advances := make([]float32, n), make([]float32, n)
	all := ""
	for i, w := range words {
		texts[i] = strings.TrimSpace(w.Text)
		widths[i], _ = measure(texts[i])
		advances[i], _ = measure(w.Text)
		all += w.Text
	}
	lineH := f * 1.1
	if isCJK(all) {
		lineH = f * 1.22
	}

	// The rows the line would be set in, and where each word starts in
	// its row.
	type spot struct {
		row int
		x   float32
	}
	spots := make([]spot, n)
	var rowWidths []float32
	x, row := float32(0), 0
	for i := range words {
		if x > 0 && x+widths[i] > wide {
			rowWidths = append(rowWidths, x)
			x, row = 0, row+1
		}
		spots[i] = spot{row: row, x: x}
		x += advances[i]
	}
	rowWidths = append(rowWidths, x)
	total := float32(len(rowWidths)) * lineH

	// The hero: of Chinese or Japanese any word, of a spaced language a
	// longer one; nearer the middle of the line the better.
	hero, best := -1, float32(-1)
	for i, t := range texts {
		if t == "" {
			continue
		}
		weight := float32(0.18)
		if !isCJK(t) {
			weight = min(float32(utf8.RuneCountInString(t))*0.08, 0.36)
		}
		middle := 1 - abs32(float32(i)-float32(n-1)/2)/float32(max(n, 1))
		if s := weight + middle*0.18; s > best {
			hero, best = i, s
		}
	}
	heroScale := 1.46 * (1 + min(0.52, max(0, best-0.48)))

	type rect struct{ l, t, r, b float32 }
	var taken []rect
	overlap := func(c rect) (bool, float32) {
		hit, area := false, float32(0)
		for _, o := range taken {
			w, h := min(c.r, o.r)-max(c.l, o.l), min(c.b, o.b)-max(c.t, o.t)
			if w > 0 && h > 0 {
				hit, area = true, area+w*h
			}
		}
		return hit, area
	}

	order := make([]int, 0, n)
	if hero >= 0 {
		order = append(order, hero)
	}
	for i := range words {
		if i != hero {
			order = append(order, i)
		}
	}
	places := make([]cadenzaPlace, n)
	crowded := false
	heroW := float32(0)
	if hero >= 0 {
		heroW = widths[hero] * 1.01 * heroScale
	}
	step := max(10, float32(math.Round(float64(f*0.14))))
	// Folia keeps the cloud to about the rows' height, which the words of
	// a long line, each with room about it, do not fit in: then as tall as
	// their room takes, and half as much again for the gaps a search in
	// rings leaves.
	left, right := -wide/2-72, wide/2+72
	room := float32(0)
	for i, t := range texts {
		if t == "" {
			continue
		}
		scale, grow, fill, pad := float32(1.01), float32(1.26), float32(1.24), float32(8)
		if i == hero {
			scale, grow, fill, pad = 1.01*heroScale, 1.48, 1.36, 16
		}
		room += (max(widths[i], f*0.18)*scale*grow + 2*pad) * (f*scale*0.95*fill + 2*pad)
	}
	tall := room / (right - left) * 0.75
	top, bottom := -max(total*0.9, lineH*1.6, tall)*spread, max(total*0.9, lineH*1.45, tall)*spread
	left, right = left*spread, right*spread
	for _, i := range order {
		if texts[i] == "" {
			// A space alone moves the row on, and takes no place.
			continue
		}
		isHero := i == hero
		scale, grow, fill, pad := float32(1.01), float32(1.26), float32(1.24), float32(8)
		if isHero {
			scale, grow, fill, pad = 1.01*heroScale, 1.48, 1.36, 16
		}
		w := max(widths[i], f*0.18)
		cw, ch := w*scale*grow, f*scale*0.95*fill
		sp := spots[i]
		px := -rowWidths[sp.row]/2 + sp.x + w/2
		py := -total/2 + lineH*(float32(sp.row)+0.5)
		if isHero {
			px, py = 0, 0
		} else if hero >= 0 {
			// Out of the hero's way, along the line between them.
			dx, dy := px, py
			d := float32(math.Hypot(float64(dx), float64(dy)))
			if d < 1 {
				dx, dy = 1, -0.65
				if px < 0 {
					dx = -1
				}
				if sp.row%2 == 1 {
					dy = 0.65
				}
			}
			if apart := heroW*0.34 + w*0.52 + pad*2; d < apart {
				nd := max(float32(math.Hypot(float64(dx), float64(dy))), 1)
				push := apart - d
				px += dx / nd * push
				py += dy / nd * push * 0.92
			}
		}
		reach := max(lineH*2.2, cw*0.75, 56, tall*1.2) * spread
		squash := float32(0.92)
		if isHero {
			reach, squash = max(20, lineH*0.5)*spread, 0.8
		}
		turn0 := float64(0)
		if hero >= 0 && !isHero {
			turn0 = math.Atan2(float64(py), float64(px))
		}
		at := func(dx, dy float32) rect {
			x, y := px+dx, py+dy
			return rect{x - cw/2 - pad, y - ch/2 - pad, x + cw/2 + pad, y + ch/2 + pad}
		}
		chosenX, chosenY := px, py
		found, fallback, fallbackScore := false, rect{}, float32(math.Inf(1))
		fx, fy := px, py
		for r := float32(0); r <= reach && !found; r += step {
			k := 1
			switch {
			case r == 0:
			case isHero:
				k = 8
			default:
				k = max(12, int(math.Round(float64(2*math.Pi*r/max(step*1.1, 10)))))
			}
			for s := range k {
				angle := turn0 + float64(s)/float64(k)*2*math.Pi
				dx, dy := r*float32(math.Cos(angle)), r*float32(math.Sin(angle))*squash
				c := at(dx, dy)
				if c.l < left || c.r > right || c.t < top || c.b > bottom {
					continue
				}
				hit, area := overlap(c)
				if score := area*2.2 + float32(math.Hypot(float64(dx), float64(dy))); score < fallbackScore {
					fallback, fallbackScore, fx, fy = c, score, px+dx, py+dy
				}
				if !hit {
					chosenX, chosenY, found = px+dx, py+dy, true
					taken = append(taken, c)
					break
				}
			}
		}
		if !found {
			crowded = crowded || texts[i] != ""
			chosenX, chosenY = fx, fy
			if fallbackScore == float32(math.Inf(1)) {
				fallback = at(0, 0)
			}
			taken = append(taken, fallback)
		}

		// Sung, it drifts away from the middle, the hero less.
		ws := seed + float64(i)*17 + float64(sp.row)*31
		random := func(k float64) float32 { return lineRandom(ws, k) }
		amount := 5 + random(6)*6
		if isHero {
			amount = 4 + random(6)*4
		}
		far := max(float32(math.Hypot(float64(chosenX), float64(chosenY))), 1)
		_, h := measure(texts[i])
		places[i] = cadenzaPlace{
			x: chosenX, y: chosenY, w: widths[i], h: h, scale: scale, hero: isHero,
			dx:   chosenX/far*amount + (random(7)-0.5)*2.4,
			dy:   chosenY/far*amount*0.72 + (random(8)-0.5)*2,
			turn: (random(3) - 0.5) * 12,
		}
	}

	var box ui.Rect
	for i, p := range places {
		if texts[i] == "" {
			continue
		}
		// At its largest, swollen and pulsing as it is sung.
		big := p.scale * 1.3 * 1.04
		r := ui.Rect{X: p.x - p.w*big/2, Y: p.y - p.h*big/2, W: p.w * big, H: p.h * big}
		if box.W == 0 {
			box = r
			continue
		}
		x0, y0 := min(box.X, r.X), min(box.Y, r.Y)
		box = ui.Rect{X: x0, Y: y0, W: max(box.X+box.W, r.X+r.W) - x0, H: max(box.Y+box.H, r.Y+r.H) - y0}
	}
	return cadenzaLayout{f: f, places: places, box: box, crowded: crowded}
}

// cadenzaFit lays out l on 心象 on a stage w by h, measure giving the
// size of a text at a size: each word searching further for a place of
// its own, which a long line may not have as Folia sets it, and smaller
// till the cloud fits.
func cadenzaFit(measure func(string, float32) (float32, float32), l *lyrics.Line, w, h float32) cadenzaLayout {
	f := cadenzaSize(w, l)
	avail := max(w-48, 120)
	n := float32(utf8.RuneCountInString(strings.ReplaceAll(l.Text, " ", "")))
	squeeze := float32(0.92)
	if n > 12 {
		squeeze = min(0.92, max(0.62, 0.92-(n-12)*0.018))
	}
	wide := min(avail, max(min(220, avail), min(w*0.72*squeeze, 820)))
	var lay cadenzaLayout
	spread := float32(1)
	for range 16 {
		lay = cadenzaPlaces(func(s string) (float32, float32) { return measure(s, f) }, l.Words, float64(l.At/time.Millisecond), f, wide, spread)
		k := min(1, avail/max(lay.box.W, 1), h*0.9/max(lay.box.H, 1))
		if !lay.crowded && k >= 0.97 || f <= 16 {
			break
		}
		if lay.crowded {
			// Folia's search keeps close to the rows: further out, every
			// word finds a place of its own.
			spread *= 1.25
		}
		if k < 0.97 {
			f = max(16, f*k*0.98)
		}
	}
	return lay
}

// cadenzaLayoutOf lays out l on 心象 in room, keeping the last few.
func (a *app) cadenzaLayoutOf(c *ui.Context, l *lyrics.Line, room ui.Rect) *cadenzaLayout {
	face := ""
	if a.lyricsOwnFont() {
		face = a.lyricFamily()
	}
	s := &a.settings
	fonts := strings.Join([]string{s.Font, s.FontLatin, s.FontJa, s.LyricFont, s.LyricFontLatin, s.LyricFontJa}, "|")
	key := cadenzaKey{line: l, words: len(l.Words), fonts: fonts, width: room.W, room: room.H}
	st := &a.cadenza
	for _, k := range st.layouts {
		if k.key == key {
			return k.layout
		}
	}
	lay := cadenzaFit(func(text string, f float32) (float32, float32) {
		return c.MeasureText(0, ui.Span{Text: text, Size: f, Weight: 800, Font: face})
	}, l, room.W, room.H)
	st.layouts = append(st.layouts, cadenzaKeyed{key, &lay})
	if len(st.layouts) > 4 {
		st.layouts = st.layouts[1:]
	}
	return &lay
}

// cadenzaChoruses returns where the choruses of the song playing are, as
// NetEase marks one and its lyrics repeat it, whether or not the bars
// show them.
func (a *app) cadenzaChoruses(lines []lyrics.Line) []netease.Chorus {
	tr := a.pl.Current()
	if tr == nil || tr.ProgramID != 0 {
		return nil
	}
	span, marked := a.chorusOf(tr)
	var first *lyrics.Line
	if len(lines) > 0 {
		first = &lines[0]
	}
	st := &a.cadenza
	if st.song != tr.ID || st.first != first || st.nLines != len(lines) || st.marked != marked {
		st.song, st.first, st.nLines, st.marked = tr.ID, first, len(lines), marked
		var official *netease.Chorus
		if marked {
			official = &span
		}
		st.chorus = chorusSegments(official, lines)
	}
	return st.chorus
}

// cadenzaEnd is when a word is done being sung, a short one given a
// tenth of a second.
func cadenzaEnd(w lyrics.Word) time.Duration { return max(w.End, w.Start+100*time.Millisecond) }

// cadenzaEase is a value at t that rests at wait till from, eases towards
// sing till to, then towards sung, k telling how fast: e^-k of the way
// left each second, as Folia eases it each frame.
func cadenzaEase(t, from, to, wait, sing, sung, k float32) float32 {
	if t < from {
		return wait
	}
	if t <= to {
		return sing + (wait-sing)*float32(math.Exp(float64(-k*(t-from))))
	}
	at := sing + (wait-sing)*float32(math.Exp(float64(-k*(to-from))))
	return sung + (at-sung)*float32(math.Exp(float64(-k*(t-to))))
}

// cadenzaGlow is how bright a word's glow is at t, from to to its time:
// up fast as it starts, held, and fading for most of a second after.
func cadenzaGlow(t, from, to float32) float32 {
	if t < from {
		return 0
	}
	d := max(to-from, 0.1)
	if t <= to {
		p := (t - from) / d
		switch {
		case p < 0.18:
			return easeOutCubic(p / 0.18)
		case p < 0.9:
			return 1
		}
		return lerp(1, 0.9, (p-0.9)/0.1)
	}
	q := 1 - clamp01((t-to)/0.9)
	return 0.9 * q * q
}

// cadenzaLetterGlow is how bright the i-th of n letters of a word glows
// at t: a short flash each, one after another through the word.
func cadenzaLetterGlow(t, from, to float32, i, n int) float32 {
	one := max(to-from, 0.1) / float32(max(n, 1))
	p := (t - (from + one*float32(i))) / (one * 6)
	g := float32(0)
	switch {
	case p <= 0 || p >= 1:
	case p < 0.3:
		g = easeOutCubic(p / 0.3)
	default:
		g = 1 - clamp01((p-0.3)/0.7)
	}
	if t > to {
		q := 1 - clamp01((t-to)/0.9)
		g *= q * q
	}
	return g
}

// cadenzaLine shows l on 心象 as it is at pos, in room, the whole line at
// opacity fade, swelling a little as it goes.
func (a *app) cadenzaLine(c *ui.Context, l *lyrics.Line, pos time.Duration, room ui.Rect, fade float32, accent ui.Color) {
	if len(l.Words) == 0 {
		return
	}
	lay := a.cadenzaLayoutOf(c, l, room)
	t := float32(pos.Seconds())
	// How much the cloud floats: Folia's for music about as loud as most
	// is, the same at every moment, for seeking to show the frame playing
	// would.
	energy, still := float32(0.35), a.motion == motionOff
	if still {
		energy = 0
	}
	// The cloud floats up and down, a little above the middle, kept in.
	cx := room.W / 2
	cy := room.H*0.44 + float32(math.Sin(float64(t)*2.3))*(3+energy*8)*b2f(!still)*float32(a.stageAmp())
	cy = min(max(cy, -lay.box.Y+8), room.H-(lay.box.Y+lay.box.H)-8)

	chorus := false
	lines, _ := a.shownLyrics()
	for _, s := range a.cadenzaChoruses(lines) {
		if l.At < s.End && l.End > s.Start {
			chorus = true
		}
	}

	// Waiting words under the sung, the word being sung over all.
	rank := func(w lyrics.Word) int {
		end := cadenzaEnd(w)
		switch {
		case pos >= w.Start-cadenzaLead && pos <= end:
			return 2
		case pos > end:
			return 1
		}
		return 0
	}
	order := make([]int, 0, len(l.Words))
	for r := range 3 {
		for i, w := range l.Words {
			if rank(w) == r {
				order = append(order, i)
			}
		}
	}

	grow := 1 + 0.05*(1-fade)
	ui.Box(c.Key(l)).Absolute().Top(0).Left(0).Right(0).Bottom(0).Opacity(fade).Scale(grow, grow).PassThrough().Children(func() {
		for _, i := range order {
			a.cadenzaWord(c.Key(i), l.Words[i], lay.places[i], i, t, lay.f, cx, cy, energy, chorus, i == len(l.Words)-1, accent)
		}
	})
}

// cadenzaWord shows a word of a line on 心象 as it is at t, seconds into
// the song, its place p, n its place in the line, f the line's size, the
// cloud's middle at cx, cy.
func (a *app) cadenzaWord(c *ui.Context, word lyrics.Word, p cadenzaPlace, n int, t, f, cx, cy, energy float32, chorus, last bool, accent ui.Color) {
	text := strings.TrimSpace(word.Text)
	if text == "" {
		return
	}
	start := float32(word.Start.Seconds())
	from := float32((word.Start - cadenzaLead).Seconds())
	to := float32(cadenzaEnd(word).Seconds())
	singing := t >= from && t <= to

	// Waiting: half its size, turned and unseen; sung: larger, sharp,
	// lit; past: back to its size, a little dimmer.
	scale := cadenzaEase(t, from, to, max(p.scale*0.5, 0.5), p.scale*1.3, p.scale, 11)
	turn := cadenzaEase(t, from, to, 20, 0, 0, 11)
	opacity := cadenzaEase(t, from, to, 0, 1, 0.82, 14)
	blur := cadenzaEase(t, from, to, 10, 0, 0, 14)
	glow := clamp01(cadenzaEase(t, from, to, 0, 1, 1, 16))
	if opacity < 0.015 {
		return
	}
	still := a.motion == motionOff
	if singing && !still {
		// Beating gently as it is sung, from nothing and back to it.
		depth := clamp01(min(t-from, to-t) / 0.15)
		scale *= 1 + float32(math.Sin(float64(t*10+start*5)))*0.04*depth
	}
	drift := float32(0)
	if t > to && !still {
		q := clamp01((t - to) / 5)
		if q < 0.5 {
			drift = 2 * q * q
		} else {
			drift = 1 - (2-2*q)*(2-2*q)/2
		}
	}
	amp := float32(a.stageAmp())
	drift *= amp
	fx := float32(math.Sin(float64(t*1.2)+float64(n)*0.6)) * energy * 4 * amp
	fy := float32(math.Cos(float64(t*1.5)+float64(n)*0.4)) * energy * 2.5 * amp

	// White, taking the accent as it is sung, and back over most of a
	// second after.
	lit := float32(0)
	switch {
	case t < start:
	case t <= to:
		lit = clamp01((t - start) / max(to-start, 0.01))
	default:
		lit = 1 - clamp01((t-to)/0.8)
	}
	color := white.Mix(accent, lit)

	box := ui.Box(c).Absolute().Left(cx+p.x-p.w/2).Top(cy+p.y-p.h/2).
		Rotate(turn+p.turn*drift).Scale(scale, scale).Translate(fx+p.dx*drift, fy+p.dy*drift).Opacity(opacity).PassThrough()
	box.Children(func() {
		// The body is rastered for its largest, the hero's beat included,
		// as stageWordBody takes a word's largest as 1.54 times wordScale.
		a.stageWordBody(c.Key("body"), text, f, p.scale*1.36/1.54, blur, color)
		if glow *= cadenzaGlow(t, start, to); glow > 0.01 || singing {
			letters := []rune(text)
			if !isCJK(text) && len(letters) > 1 {
				// A word of letters lights letter by letter.
				ui.Row(c.Key("glow")).Absolute().Top(0).Left(0).Blur(f * 0.22).PassThrough().Children(func() {
					for i, r := range letters {
						g := cadenzaLetterGlow(t, start, to, i, len(letters)) * clamp01(cadenzaEase(t, from, to, 0, 1, 1, 16))
						ui.Text(c.Key(i), string(r)).FontSize(f).FontWeight(800).NoWrap().TextColor(accent.Alpha(min(0.95, g)))
					}
				})
			} else if glow > 0.01 {
				ui.Text(c.Key("glow"), text).Absolute().Top(0).Left(0).FontSize(f).FontWeight(800).NoWrap().
					TextColor(accent.Alpha(min(0.95, glow))).Blur(f * 0.22).PassThrough()
			}
		}
		if chorus && singing && t >= start {
			// In a chorus, a ring widening about the word as it is sung.
			sung := clamp01((t - start) / max(to-start, 0.01))
			ui.Box(c.Key("ring")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Draw(func(pt *ui.Painter, r ui.Rect) {
				rad := max(r.W, r.H*1.08) * (0.55 + sung*0.45)
				x, y := r.X+r.W/2, r.Y+r.H/2
				pt.Stroke(ui.Rect{X: x - rad, Y: y - rad, W: 2 * rad, H: 2 * rad}, accent.Alpha(0.45*(1-sung)), rad, 1.2/max(scale, 0.5))
			})
		}
	})
	if a.settings.StageSparks {
		stageSparks(box, t-start, float64(word.Start/time.Millisecond), last, accent)
	}
}
