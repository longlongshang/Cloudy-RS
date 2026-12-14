package app

import (
	"math"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/scene"
)

// scenePick is the group of sets 换景 chose for the song playing, from
// what is known of it: its wiki's styles, tags and tempo, how loud it is,
// its cover and how dense its lyrics are.
type scenePick struct {
	key    scenePickKey
	chosen int // what the song's features say
	shown  int // the group shown, which follows chosen at a section's start
	sec    int // the section shown last
	last   int // the group shown last, the listener's own if chosen
	from   int // the group the section before was shown in
	track  int64
	asked  int64 // the song whose loudness curve was asked for
}

// scenePickKey is what the choice was made of.
type scenePickKey struct {
	track       int64
	wiki, curve bool
	art         *artwork
	head        *lyrics.Line
	lines       int
}

// sceneGroup is the group song tr is set in at t seconds, and the one the
// section before was: the listener's own choice for it or its artist, or
// else what its features suit. What the features suit can change as they
// come in (its wiki, its loudness, its cover); the change shows at the
// next section, not in the middle of one.
func (a *app) sceneGroup(tr *netease.Track, lines []lyrics.Line, art *artwork, plan *scenePlan, t float64) (group, from int) {
	if tr == nil {
		return 0, 0
	}
	pk := &a.scene.pick
	if pk.asked != tr.ID {
		pk.asked = tr.ID
		a.pl.EnsureCurve()
	}
	var ws *wikiState
	if wikiShown(tr) {
		ws = a.wikiFor(tr)
	}
	curve, measured := a.pl.LoudnessCurve()
	if art != nil && (art.failed || art.bmp == nil) {
		art = nil
	}
	key := scenePickKey{track: tr.ID, wiki: ws != nil && ws.wiki != nil, curve: measured, art: art, lines: len(lines)}
	if len(lines) > 0 {
		key.head = &lines[0]
	}
	if key != pk.key {
		f := scene.Features{Energy: math.NaN(), Seed: tr.ID, Density: scene.Density(lines), Instrumental: len(lines) == 0}
		if key.wiki {
			facts := map[string][]string{}
			for _, fact := range ws.wiki.Facts {
				facts[fact.Label] = fact.Values
			}
			f.Styles, f.Moods, f.BPM = scene.Wiki(facts)
			f.Instrumental = f.Instrumental || scene.Instrumental(facts)
		}
		if e, ok := scene.Energy(curve); measured && ok {
			f.Energy = e
		}
		if art != nil {
			f.Cover, f.HasCover = art.scene, true
		}
		pk.chosen = sceneOffered(int(scene.Choose(f).Group))
		if pk.key.track != tr.ID {
			pk.shown, pk.last, pk.sec = pk.chosen, pk.chosen, -1
		}
		pk.key = key
	}
	si := 0
	for i := range plan.secs {
		if plan.secs[i].start <= t {
			si = i
		}
	}
	if si != pk.sec {
		pk.shown, pk.from = pk.chosen, pk.last
	}
	pk.sec = si
	// The listener's own choice comes first; what the features suit is
	// still worked out, for the menu to name it.
	group = pk.shown
	if g, ok := a.sceneOwnGroup(tr); ok {
		group = g
	}
	pk.last = group
	return group, pk.from
}

// sceneOwnGroup is the group the listener chose for song tr, or for its
// first artist.
func (a *app) sceneOwnGroup(tr *netease.Track) (int, bool) {
	if g, ok := a.settings.SceneSong[tr.ID]; ok && g >= 0 && g < len(sceneGroups) && sceneOpen[g] {
		return g, true
	}
	if len(tr.Artists) > 0 {
		if g, ok := a.settings.SceneArtist[tr.Artists[0].ID]; ok && g >= 0 && g < len(sceneGroups) && sceneOpen[g] {
			return g, true
		}
	}
	return 0, false
}

// sceneMenu is 换景's part of the style menu: which group the song is set
// in, and its artist's songs.
func (a *app) sceneMenu() []menuAction {
	tr := a.pl.Current()
	open := 0
	for _, ok := range sceneOpen {
		if ok {
			open++
		}
	}
	if tr == nil || open < 2 {
		return nil
	}
	s := &a.settings
	auto := sceneGroupNames[a.scene.pick.chosen]
	set := func(m *map[int64]int, id int64, g int) func() {
		return func() {
			if g < 0 {
				delete(*m, id)
			} else {
				if *m == nil {
					*m = map[int64]int{}
				}
				(*m)[id] = g
			}
			s.save()
		}
	}
	own, ok := s.SceneSong[tr.ID]
	song := []menuAction{{label: "自动（" + auto + "）", checked: !ok, do: set(&s.SceneSong, tr.ID, -1)}}
	note := "自动"
	for g, name := range sceneGroupNames {
		if !sceneOpen[g] {
			continue
		}
		song = append(song, menuAction{label: name, checked: ok && own == g, do: set(&s.SceneSong, tr.ID, g)})
		if ok && own == g {
			note = name
		}
	}
	out := []menuAction{{label: "这首用", note: note, sub: [][]menuAction{song}}}
	if len(tr.Artists) > 0 && tr.Artists[0].ID > 0 {
		id := tr.Artists[0].ID
		own, ok := s.SceneArtist[id]
		artist := []menuAction{{label: "不指定", checked: !ok, do: set(&s.SceneArtist, id, -1)}}
		note := "不指定"
		for g, name := range sceneGroupNames {
			if !sceneOpen[g] {
				continue
			}
			artist = append(artist, menuAction{label: name, checked: ok && own == g, do: set(&s.SceneArtist, id, g)})
			if ok && own == g {
				note = name
			}
		}
		out = append(out, menuAction{label: tr.Artists[0].Name + "的歌都用", note: note, sub: [][]menuAction{artist}})
	}
	return out
}
