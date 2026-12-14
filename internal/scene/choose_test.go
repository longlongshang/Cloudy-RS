package scene

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

type fixtureSong struct {
	ID            int64
	Name          string
	Styles, Moods []string
	BPM, Energy   float64
	Cover         Cover
	Lang          string
	Density       float64
	Group         Group
	Sections      []struct {
		Start  float64 `json:"s"`
		End    float64 `json:"e"`
		Chorus bool
		Level  float64 `json:"e01"`
	}
}

func fixtureSongs(t *testing.T) []fixtureSong {
	t.Helper()
	b, err := os.ReadFile("testdata/songs.json")
	if err != nil {
		t.Fatal(err)
	}
	var songs []fixtureSong
	if err := json.Unmarshal(b, &songs); err != nil {
		t.Fatal(err)
	}
	if len(songs) != 50 {
		t.Fatalf("got %d fixture songs, want 50", len(songs))
	}
	return songs
}

// The choices for the fifty preview songs match the groups picked by rule v8.
func TestChooseFixtureSongs(t *testing.T) {
	for _, song := range fixtureSongs(t) {
		got := Choose(Features{
			Styles: song.Styles, Moods: song.Moods, BPM: song.BPM, Energy: song.Energy,
			Cover: song.Cover, HasCover: true, Instrumental: song.Lang == "inst",
			Density: song.Density, Seed: song.ID,
		})
		if got.Group != song.Group {
			t.Errorf("%s (%d): group %v, want %v, scores %v", song.Name, song.ID, got.Group, song.Group, got.Scores)
		}
	}
}

// Missing measurements leave only the scores for zero lyric density.
func TestChooseUnknown(t *testing.T) {
	got := Choose(Features{Energy: math.NaN()})
	if want := [4]float64{0.1, 0, 0.25, 0}; got.Scores != want {
		t.Errorf("scores %v, want %v", got.Scores, want)
	}
}

// Every fixture section gets a role, and songs with a chorus get at least one loud section.
func TestRolesFixtureSongs(t *testing.T) {
	for _, song := range fixtureSongs(t) {
		sections := make([]Section, len(song.Sections))
		chorus := false
		for i, s := range song.Sections {
			sections[i] = Section{
				Start:  time.Duration(s.Start * float64(time.Second)),
				End:    time.Duration(s.End * float64(time.Second)),
				Chorus: s.Chorus,
				Level:  s.Level,
			}
			chorus = chorus || s.Chorus
		}
		roles := Roles(sections)
		if len(roles) != len(sections) {
			t.Errorf("%s (%d): got %d roles for %d sections", song.Name, song.ID, len(roles), len(sections))
		}
		if chorus && !slices.Contains(roles, Loud) {
			t.Errorf("%s (%d): has a chorus but no loud section", song.Name, song.ID)
		}
	}
}
