package player

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"

	"netease-music-mygo/internal/automix"
)

// Performance mode (#396): where it is on and the stems hand a join over,
// the song ending builds up to the drum swap, which lands as the drop. Its
// drums, and from 75% on its other as well, are taken over by a stutter of
// themselves: shorter and shorter slices of the bar before the swap, each
// level half as long as the one before, played faster as it goes; at the
// top a spin back ends it. Planned against the swap and rendered before it
// plays, with Folia's numbers.
//
// After Folia's expansion gesture (chthollyphile/folia-major,
// src/services/automix/expansionGesture.ts, AGPL-3.0, as Cloudy is).

const (
	minSpanSec         = 0.35
	expansionEdgeSec   = 0.002
	spinbackTopRate    = 2.6
	spinbackDecay      = 0.35
	shallowestDivision = 2
	// maskEdgeSec is how long the stems taken over take to go and come
	// back: a step of Folia's curves, 200 points a second.
	maskEdgeSec = 0.005
)

// An expansionStep is how far a build-up goes, at an intensity.
type expansionStep struct {
	at, beats     float64
	levels        int
	topRate       float64
	spinbackBeats float64
}

var expansionSteps = [...]expansionStep{
	{at: 0.25, beats: 2, levels: 1, topRate: 1.02},
	{at: 0.5, beats: 4, levels: 2, topRate: 1.06},
	{at: 0.75, beats: 8, levels: 3, topRate: 1.12, spinbackBeats: 0.5},
	{at: 1, beats: 12, levels: 3, topRate: 1.2, spinbackBeats: 1},
}

func nearestStep(intensity float64) expansionStep {
	best := expansionSteps[0]
	for _, s := range expansionSteps {
		if math.Abs(s.at-intensity) < math.Abs(best.at-intensity) {
			best = s
		}
	}
	return best
}

// levelShare is the share of a build of levels levels the level level
// takes: each half the one before.
func levelShare(level, levels int) float64 {
	return (1 / math.Pow(2, float64(level))) / (2 - 1/math.Pow(2, float64(levels-1)))
}

// chooseIntensity is how hard to build into a song that starts hot or not,
// lift dB louder than the end of the one before (NaN for unknown).
func chooseIntensity(startsHot bool, lift float64) float64 {
	score := 0.5
	if startsHot {
		score += 0.25
	}
	if !math.IsNaN(lift) && !math.IsInf(lift, 0) {
		switch {
		case lift >= 3:
			score += 0.25
		case lift <= -3:
			score -= 0.5
		case lift <= -1:
			score -= 0.25
		}
	}
	return nearestStep(min(1, max(0.25, score))).at
}

// A repeat is a slice of the song, from sourceAt seconds of the join for
// length, looped from at for length at rate.
type repeat struct{ at, length, sourceAt, rate float64 }

// An expansion is a build-up planned, in seconds of the join: from from to
// the swap at to.
type expansion struct {
	intensity float64
	from, to  float64
	other     bool // the other is taken over as well as the drums
	levels    int
	repeats   []repeat
	spinback  float64
	reason    string
}

// planExpansion lays a build-up at intensity out before the swap: bar is
// the ending song's in seconds, 0 for unknown, and beatsPerBar its beats.
// Nil where there is not room for one.
func planExpansion(intensity, swap, bar, window float64, beatsPerBar int) *expansion {
	step := nearestStep(intensity)
	if bar <= 0 {
		bar = window / 4
	}
	beat := bar / float64(max(1, beatsPerBar))
	asked := step.beats * beat
	span := min(asked, swap)
	if math.IsNaN(span) || span < minSpanSec {
		return nil
	}
	from := swap - span
	divisionAt := func(level int) float64 { return beat / (shallowestDivision * math.Pow(2, float64(level))) }
	levels := step.levels
	for levels > 1 && span*levelShare(levels-1, levels) < divisionAt(levels-1)*2 {
		levels--
	}
	var reps []repeat
	levelStart := 0.0
	for level := range levels {
		levelSpan := span * levelShare(level, levels)
		count := max(1, int(math.Round(levelSpan/divisionAt(level))))
		length := levelSpan / float64(count)
		wanted := from + levelStart
		snapped := swap - math.Round((swap-wanted)/beat)*beat
		sourceAt := max(0, min(snapped, swap-length))
		for i := range count {
			reps = append(reps, repeat{at: levelStart + float64(i)*length, length: length, sourceAt: sourceAt, rate: 1})
		}
		levelStart += levelSpan
	}
	last := max(1, len(reps)-1)
	for i := range reps {
		reps[i].rate = 1 + (step.topRate-1)*float64(i)/float64(last)
	}
	spin := min(step.spinbackBeats*beat, span/3)
	reason := fmt.Sprintf("%d%% build, %.2fs (%d levels, %d repeats", int(math.Round(step.at*100)), span, levels, len(reps))
	if spin > 0 {
		reason += fmt.Sprintf(", %.2fs spinback", spin)
	}
	reason += ")"
	if span < asked-1e-6 {
		reason += fmt.Sprintf(", shortened from %.2fs to clear the swap", asked)
	}
	return &expansion{intensity: step.at, from: from, to: swap, other: step.at >= 0.75, levels: levels,
		repeats: reps, spinback: spin, reason: reason}
}

// renderExpansion is the build-up made of channels, the stems it takes
// over from the join's start, rate frames a second of the join: from
// plan.from to plan.to.
func renderExpansion(channels [][]float32, plan *expansion, rate float64) [][]float32 {
	total := max(1, int(math.Round((plan.to-plan.from)*rate)))
	out := make([][]float32, len(channels))
	for c := range out {
		out[c] = make([]float32, total)
	}
	edge := max(1, int(math.Round(expansionEdgeSec*rate)))
	spinFrom := total
	if plan.spinback > 0 {
		spinFrom = max(0, total-int(math.Round(plan.spinback*rate)))
	}
	for _, r := range plan.repeats {
		start := int(math.Round(r.at * rate))
		stop := min(total, spinFrom, start+int(math.Round(r.length*rate)))
		if stop <= start {
			continue
		}
		sliceAt := int(math.Round(r.sourceAt * rate))
		sliceLen := float64(max(1, int(math.Round(r.length*rate))))
		run := stop - start
		fade := float64(max(1, min(edge, run/2)))
		for c, src := range channels {
			dst := out[c]
			for i := range run {
				phase := math.Mod(float64(i)*r.rate, sliceLen)
				read := sliceAt + int(math.Floor(phase))
				var s float32
				if read >= 0 && read < len(src) {
					s = src[read]
				}
				toWrap := min(phase, sliceLen-phase) / r.rate
				shape := min(1, toWrap/fade, float64(run-1-i)/fade)
				dst[start+i] = s * float32(max(0, shape))
			}
		}
	}
	if spinFrom < total {
		run := total - spinFrom
		origin := math.Round(plan.to * rate)
		decay := max(1, int(math.Round(float64(run)*spinbackDecay)))
		for c, src := range channels {
			dst := out[c]
			read := origin
			for i := range run {
				read -= 1 + (spinbackTopRate-1)*float64(i)/float64(run)
				at := int(math.Floor(read))
				var s float32
				if at >= 0 && at < len(src) {
					s = src[at]
				}
				gain := 1.0
				if left := run - 1 - i; left < decay {
					gain = float64(left) / float64(decay)
				}
				dst[spinFrom+i] = s * float32(gain)
			}
		}
	}
	return out
}

// A buildUp is a build-up planned and rendered for a stem plan: what plays
// from frame at of the song's source, two channels, over the stems it
// takes over.
type buildUp struct {
	plan   *expansion
	at     int64
	render [2][]float32
}

// mask is how much of the stems the build-up takes over sound at second s
// of the join: none within it, back over a step at its edges.
func (b *buildUp) mask(s float64) float64 {
	if b == nil {
		return 1
	}
	switch {
	case s < b.plan.from-maskEdgeSec || s >= b.plan.to+maskEdgeSec:
		return 1
	case s < b.plan.from:
		return (b.plan.from - s) / maskEdgeSec
	case s >= b.plan.to:
		return (s - b.plan.to) / maskEdgeSec
	}
	return 0
}

// sample is what the build-up plays at frame on channel c.
func (b *buildUp) sample(frame int64, c int) float64 {
	if b == nil {
		return 0
	}
	i := frame - b.at
	if i < 0 || i >= int64(len(b.render[c])) {
		return 0
	}
	return float64(b.render[c][i])
}

// buildFor plans and renders the build-up of o, the stem plan of the song
// ending, at intensity: bar is its bar in seconds of the join, 0 unknown,
// and beatsPerBar its beats. Nil where there is no room for one or its
// stems cannot be read.
func buildFor(o *stemPlan, intensity, bar float64, beatsPerBar int) *buildUp {
	plan := planExpansion(intensity, o.h.swap, bar, o.wall, beatsPerBar)
	if plan == nil {
		return nil
	}
	w := o.w
	n := int64(math.Round(plan.to * o.perSec))
	off := o.from - w.from
	if off < 0 || off+n > w.n || len(w.pcm) < int(2*(off+n)) {
		return nil
	}
	f, err := os.Open(w.Path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw := make([]byte, n*automix.StemsPerFrame*2)
	if _, err := f.ReadAt(raw, off*automix.StemsPerFrame*2); err != nil {
		return nil
	}
	// The drums, and the other with them, as the layer takes them: the
	// other the song less the three.
	src := [][]float32{make([]float32, n), make([]float32, n)}
	for i := range n {
		for c := range int64(2) {
			stem := func(k int64) float64 {
				return float64(int16(binary.LittleEndian.Uint16(raw[2*(i*automix.StemsPerFrame+k):]))) / 32767
			}
			d := stem(c)
			s := d
			if plan.other {
				s += float64(w.pcm[2*(off+i)+c]) - d - stem(2+c) - stem(4+c)
			}
			src[c][i] = float32(s)
		}
	}
	r := renderExpansion(src, plan, o.perSec)
	return &buildUp{plan: plan, at: o.from + int64(math.Round(plan.from*o.perSec)), render: [2][]float32{r[0], r[1]}}
}
