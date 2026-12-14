// Package scene is what 换景, a style of the stage, knows of a song: the
// sections it is cut into, how loud each is and so which of a group's
// three sets it takes, and which group of sets suits the song.
//
// A song is cut by its lyrics, where a line starts, into stretches of
// some twenty seconds; a stretch whose lines are mostly sung again
// elsewhere is a chorus. How loud each is comes from the player's
// short-term loudness (player.LoudnessCurve), measured once the song has
// been decoded; until then a chorus is loud and the rest is not. The rules
// were tried on fifty songs in the preview of issue #515.
package scene

import (
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"netease-music-mygo/internal/lyrics"
)

// A Role is how a section is set: quiet, middling or loud.
type Role int

const (
	Quiet Role = iota
	Middle
	Loud
)

// A Section is a stretch of a song, from Start to End.
type Section struct {
	Start, End time.Duration
	// Chorus says most of its lines are sung again elsewhere in the song.
	Chorus bool
	// Level is how loud it is, 0 for -30 LUFS to 1 for -6, NaN while not
	// known.
	Level float64
}

// The length of a section: a new one starts at the first line at least
// sectionMin into the one before, unless less than sectionTail of the song
// is left; a song without lines is cut every quietBlock or so.
const (
	sectionMin  = 16 * time.Second
	sectionTail = 10 * time.Second
	quietBlock  = 20 * time.Second
)

// Sections cuts a song of length dur, with lines, into its sections.
func Sections(lines []lyrics.Line, dur time.Duration) []Section {
	if dur <= 0 && len(lines) > 0 {
		dur = max(lines[len(lines)-1].End, lines[len(lines)-1].At+5*time.Second)
	}
	if dur <= 0 {
		return nil
	}
	var cuts []time.Duration
	cuts = append(cuts, 0)
	if len(lines) == 0 {
		n := max(4, int(math.Round(float64(dur)/float64(quietBlock))))
		for i := 1; i < n; i++ {
			cuts = append(cuts, dur*time.Duration(i)/time.Duration(n))
		}
	} else {
		for _, l := range lines {
			if l.At-cuts[len(cuts)-1] >= sectionMin && dur-l.At >= sectionTail {
				cuts = append(cuts, l.At)
			}
		}
	}
	sung := map[string]int{}
	for _, l := range lines {
		sung[lineKey(l.Text)]++
	}
	secs := make([]Section, len(cuts))
	for i, at := range cuts {
		end := dur
		if i+1 < len(cuts) {
			end = cuts[i+1]
		}
		n, again := 0, 0
		for _, l := range lines {
			if l.At >= at && l.At < end {
				n++
				if sung[lineKey(l.Text)] >= 2 {
					again++
				}
			}
		}
		secs[i] = Section{Start: at, End: end, Chorus: n >= 2 && again*2 > n, Level: math.NaN()}
	}
	return secs
}

// lineKey is a line as its letters and digits are, for telling the same
// line sung again.
func lineKey(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

// Levels sets how loud each section is from curve, the song's short-term
// loudness, a value in LUFS each second from its start.
func Levels(secs []Section, curve []float32) {
	for i := range secs {
		s := &secs[i]
		from, to := int(s.Start/time.Second), int(s.End/time.Second)
		from, to = min(max(from, 0), len(curve)), min(max(to, 0), len(curve))
		if to <= from {
			s.Level = math.NaN()
			continue
		}
		sum := 0.0
		for _, v := range curve[from:to] {
			sum += float64(v)
		}
		s.Level = min(1, max(0, (sum/float64(to-from)+30)/24))
	}
}

// Roles is how each of secs is set. Where they are all measured, by how
// loud each is among the song's own: a chorus a little louder, the loudest
// two fifths loud, the quietest quarter quiet; a song that hardly changes
// has only its choruses loud. Else by the lyrics: a chorus is loud, the
// opening quiet, the rest middling.
func Roles(secs []Section) []Role {
	roles := make([]Role, len(secs))
	if len(secs) == 0 {
		return roles
	}
	measured := true
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range secs {
		if math.IsNaN(s.Level) {
			measured = false
			break
		}
		lo, hi = min(lo, s.Level), max(hi, s.Level)
	}
	if !measured {
		for i, s := range secs {
			switch {
			case s.Chorus:
				roles[i] = Loud
			case i == 0:
				roles[i] = Quiet
			default:
				roles[i] = Middle
			}
		}
		return roles
	}
	if hi-lo < 0.08 {
		for i, s := range secs {
			roles[i] = Middle
			if s.Chorus {
				roles[i] = Loud
			}
		}
		return roles
	}
	x := make([]float64, len(secs))
	for i, s := range secs {
		x[i] = (s.Level - lo) / (hi - lo)
		if s.Chorus {
			x[i] += 0.15
		}
	}
	sorted := slices.Clone(x)
	slices.Sort(sorted)
	at := func(p float64) float64 { return sorted[min(len(sorted)-1, int(p*float64(len(sorted))))] }
	loud, quiet := at(0.6), at(0.25)
	for i, v := range x {
		switch {
		case v >= loud:
			roles[i] = Loud
		case v <= quiet:
			roles[i] = Quiet
		default:
			roles[i] = Middle
		}
	}
	return roles
}
