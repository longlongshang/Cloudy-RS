package scene

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// A Group is a family of sets for the song.
type Group int

const (
	GroupQuiet Group = iota
	GroupPaper
	GroupGeo
	GroupPop
)

// Cover describes the brightness, saturation, warmth and photographic detail of the cover.
type Cover struct{ L, S, Warm, Photo float64 }

// Features holds what is known of a song when choosing its group.
type Features struct {
	Styles, Moods []string // NetEase wiki 曲风 and 推荐标签.
	BPM           float64  // Wiki BPM if valid, else measured. Zero is unknown.
	Energy        float64  // 0 to 1 from the loudness curve, or NaN while unknown.
	Cover         Cover
	HasCover      bool
	Instrumental  bool
	Density       float64 // Lyric density, from 0 to 1.
	Seed          int64   // The song's id.
}

// Choice gives the group, all four scores in group order, and whether the top two were close.
type Choice struct {
	Group  Group
	Scores [4]float64
	Close  bool
}

type styleTerm struct {
	name   string
	coarse bool
}

// styleTerms prefers a known sub-style and counts each matched name once.
func styleTerms(styles []string) []styleTerm {
	seen := make(map[string]bool)
	var terms []styleTerm
	for _, style := range styles {
		parent, rest, _ := strings.Cut(style, "-")
		sub, _, _ := strings.Cut(rest, "-")
		name := parent
		_, specific := styleWeights[sub]
		if specific {
			name = sub
		}
		if _, ok := styleWeights[name]; ok && !seen[name] {
			seen[name] = true
			terms = append(terms, styleTerm{name: name, coarse: !specific})
		}
	}
	return terms
}

func styleVec(name string, bpm float64) [4]float64 {
	if name == "摇滚" && bpm != 0 && bpm < 100 {
		return [4]float64{0, 0.7, 0.1, 0.3}
	}
	return styleWeights[name]
}

// energyOf blends loudness with mood tags, giving the tags more weight
// when they suggest much higher energy.
func energyOf(f Features) float64 {
	loud := f.Energy
	up, down := 0, 0
	for _, mood := range f.Moods {
		if energyUp[mood] {
			up++
		}
		if energyDown[mood] {
			down++
		}
	}
	if up+down == 0 {
		return loud
	}
	tag := 0.5 + 0.4*float64(up-down)/float64(up+down)
	if tag-loud > 0.4 {
		return loud*0.4 + tag*0.6
	}
	return loud*0.8 + tag*0.2
}

func bump(x, center, width float64) float64 {
	d := (x - center) / width
	return math.Exp(-0.5 * (d * d))
}

func clamp(v, low, high float64) float64 {
	return max(low, min(high, v))
}

func scoreGroups(f Features) [4]float64 {
	var scores [4]float64
	add := func(term [4]float64) {
		for i, v := range term {
			scores[i] += v
		}
	}
	bpm := f.BPM
	styles := styleTerms(f.Styles)
	if len(styles) > 0 {
		scale := 1 / math.Sqrt(float64(len(styles)))
		for i, t := range styles {
			first, coarse := 1.0, 1.0
			if i == 0 {
				first = 1.3
			}
			if t.coarse {
				coarse = coarseScale
			}
			term := styleVec(t.name, bpm)
			for j, w := range term {
				term[j] = w * 1.1 * scale * first * coarse
			}
			add(term)
		}
	}
	var moods [][4]float64
	seen := make(map[string]bool)
	for _, mood := range f.Moods {
		if weights, ok := moodWeights[mood]; ok && !seen[mood] {
			seen[mood] = true
			moods = append(moods, weights)
		}
	}
	if len(moods) > 0 {
		scale := 1 / math.Sqrt(float64(len(moods)))
		for _, term := range moods {
			for i, w := range term {
				term[i] = w * 0.6 * scale
			}
			add(term)
		}
	}
	if bpm != 0 && !math.IsNaN(bpm) {
		add([4]float64{bump(bpm, 72, 16) * 0.6, bump(bpm, 100, 13) * 0.5, bump(bpm, 140, 22) * 0.5, bump(bpm, 120, 18) * 0.4})
	}
	if !math.IsNaN(f.Energy) {
		e := energyOf(f)
		add([4]float64{(1 - e) * 0.7, bump(e, 0.6, 0.18) * 0.5, bump(e, 0.9, 0.18) * 0.45, clamp((e-0.7)/0.25, 0, 1) * 0.7})
	}
	if f.HasCover {
		c := f.Cover
		add([4]float64{bump(c.L, 0.55, 0.22) * 0.15, bump(c.L, 0.6, 0.2) * 0.12, (1 - c.L) * 0.4, bump(c.L, 0.68, 0.2) * 0.2})
		add([4]float64{(1 - c.S) * 0.3, bump(c.S, 0.38, 0.18) * 0.25, bump(c.S, 0.6, 0.25) * 0.15, c.S * 0.5})
		warm := (c.Warm + 1) / 2
		add([4]float64{0, warm * 0.3, (1 - warm) * 0.2, 0})
		add([4]float64{c.Photo * 0.35, (1 - c.Photo) * 0.15, (1 - c.Photo) * 0.15, 0})
	}
	if f.Instrumental {
		add([4]float64{0.15, 0, 0.3, 0})
	} else {
		d := f.Density
		add([4]float64{(1 - d) * 0.1, 0, (1 - d) * 0.25, d * 0.3})
	}
	return scores
}

// Choose picks a group from its scores. If the top two differ by less
// than 0.05, an odd seed takes the runner-up.
func Choose(f Features) Choice {
	scores := scoreGroups(f)
	order := [4]Group{GroupQuiet, GroupPaper, GroupGeo, GroupPop}
	slices.SortStableFunc(order[:], func(a, b Group) int {
		return cmp.Compare(scores[b], scores[a])
	})
	group := order[0]
	close := scores[group]-scores[order[1]] < 0.05
	if close && f.Seed%2 != 0 {
		group = order[1]
	}
	return Choice{Group: group, Scores: scores, Close: close}
}
