package player

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

func TestLoudGain(t *testing.T) {
	for _, c := range []struct {
		l    loudness
		want float64
	}{
		{loudness{Gain: -6.6, Peak: 1}, math.Pow(10, -2.6/20)},
		// Quiet, it is lifted, but not past its peak.
		{loudness{Gain: 3, Peak: 0.8}, 1.25},
		{loudness{Gain: -4}, 1},
		{loudness{Gain: unknownGain, Peak: 0.99}, math.Pow(10, (unknownGain+normPreamp)/20)},
	} {
		if g := loudGain(c.l); math.Abs(g-c.want) > 1e-9 {
			t.Errorf("%+v: %v, want %v", c.l, g, c.want)
		}
	}
}

// Gain 0 is what NetEase sends of a song it did not measure, peak or not:
// it is not taken for a song measured at 0 dB.
func TestStreamLoudnessUnknown(t *testing.T) {
	for _, st := range []*netease.Stream{nil, {}, {Peak: 0.98}} {
		if _, ok := streamLoudness(st); ok {
			t.Errorf("%+v taken as measured", st)
		}
	}
	if l, ok := streamLoudness(&netease.Stream{Gain: -9.2, Peak: 0.97}); !ok || l.Gain != -9.2 || l.Peak != 0.97 {
		t.Errorf("measured stream: %+v %v", l, ok)
	}
}

// sine is a decoder of a stereo sine, both channels alike.
type sine struct {
	rate   int
	freq   float64
	amp    float64
	frames int64
	at     int64
}

func (s *sine) SampleRate() int           { return s.rate }
func (s *sine) Channels() int             { return 2 }
func (s *sine) SetPosition(f int64) error { s.at = f; return nil }
func (s *sine) Len() int64                { return s.frames }
func (s *sine) Read(buf []float32) (int, error) {
	n := 0
	for n+2 <= len(buf) && s.at < s.frames {
		v := float32(s.amp * math.Sin(2*math.Pi*s.freq*float64(s.at)/float64(s.rate)))
		buf[n], buf[n+1] = v, v
		n += 2
		s.at++
	}
	if s.at >= s.frames {
		return n, io.EOF
	}
	return n, nil
}

// EBU Tech 3341's first case: a 1 kHz sine at -23 dBFS in both channels
// measures -23 LUFS, at the rates songs come in.
func TestMeasureReference(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000} {
		amp := math.Pow(10, -23.0/20)
		got, err := measure(context.Background(), &sine{rate: rate, freq: 1000, amp: amp, frames: int64(rate) * 20})
		if err != nil {
			t.Fatal(err)
		}
		if !got.loudKnown {
			t.Fatalf("%d Hz: integrated loudness is unknown", rate)
		}
		l := got.loud
		if want := loudRef + 23; math.Abs(l.Gain-want) > 0.1 {
			t.Errorf("%d Hz: gain %.3f dB, want %.1f", rate, l.Gain, want)
		}
		if math.Abs(l.Peak-amp) > 1e-3 {
			t.Errorf("%d Hz: peak %.4f, want %.4f", rate, l.Peak, amp)
		}
	}
}

// Silence has a curve at the floor and no integrated loudness.
func TestMeasureSilence(t *testing.T) {
	got, err := measure(context.Background(), &sine{rate: 44100, frames: 44100 * 5})
	if err != nil {
		t.Fatal(err)
	}
	if got.loudKnown || !slices.Equal(got.curve, []float32{-70, -70, -70, -70, -70}) {
		t.Errorf("silence: %+v", got)
	}
}

// The curve follows a jump in level through each trailing three-second window.
func TestShortTermLoudness(t *testing.T) {
	const rate = 11025
	m := newLoudMeter(rate, 2)
	buf := make([]float32, 8192)
	for _, s := range []sine{
		{rate: rate, freq: 1000, amp: math.Pow(10, -43.0/20), frames: 4 * rate},
		{rate: rate, freq: 1000, amp: math.Pow(10, -23.0/20), frames: 4*rate - 1},
	} {
		for {
			n, err := s.Read(buf)
			m.feed(buf[:n])
			if err == io.EOF {
				break
			}
		}
	}
	// A stereo 1 kHz sine measures its peak level in LUFS. Average
	// power before converting to LUFS, including silence at the start.
	quiet, loud := math.Pow(10, -43.0/10), math.Pow(10, -23.0/10)
	want := []float64{
		-43 + 10*math.Log10(1.0/3), -43 + 10*math.Log10(2.0/3), -43, -43,
		10 * math.Log10((2*quiet+loud)/3), 10 * math.Log10((quiet+2*loud)/3), -23,
	}
	got := m.shortTerm()
	if len(got) != len(want) {
		t.Fatalf("curve has %d points, want %d", len(got), len(want))
	}
	for i, v := range got {
		if math.Abs(float64(v)-want[i]) > 1 {
			t.Errorf("second %d: %.2f LUFS, want %.2f", i+1, v, want[i])
		}
	}
}

// Curves round-trip at half-LU precision and the file keeps at most curveLimit tracks.
func TestCurvesKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loudcurve.json")
	if err := os.WriteFile(path, []byte(`{"n1":"AA==", "broken"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := OpenCurves(path); len(c.known) != 0 {
		t.Fatal("kept curves from a malformed file")
	}
	c := OpenCurves("")
	for i := 0; i < curveLimit; i++ {
		c.put("n"+strconv.Itoa(i), []float32{-23})
	}
	c.put("p42", []float32{-70, -45.26, -30.24, -19.5})
	c.path = path
	c.save()

	again := OpenCurves(path)
	if got, want := again.get("p42"), []float32{-70, -45.5, -30, -19.5}; !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var kept map[string][]byte
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	if len(kept) != curveLimit || len(kept["p42"]) != 4 {
		t.Errorf("kept %d tracks and %d bytes for p42", len(kept), len(kept["p42"]))
	}
}

// What was measured is kept in the file, and read back from it.
func TestLoudnessKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loudness.json")
	l := OpenLoudness(path)
	l.put("n42", loudness{Gain: -7.25, Peak: 0.912})
	l.put("bad", loudness{Gain: math.NaN()})
	l.save()
	again := OpenLoudness(path)
	if v, ok := again.get("n42"); !ok || v.Gain != -7.25 || v.Peak != 0.912 {
		t.Errorf("kept %+v %v", v, ok)
	}
	if _, ok := again.get("bad"); ok {
		t.Error("kept a gain that is no number")
	}
	var none *Loudness
	none.put("n1", loudness{Gain: -3})
	if _, ok := none.get("n1"); ok {
		t.Error("no store keeps nothing")
	}
}

// A song starts at its known gain or the gain of most songs, and
// NetEase's gain is kept by id for a later download.
func TestStartGain(t *testing.T) {
	p := New(func(func()) {})
	p.Loud = OpenLoudness("")
	keys := [2]string{"", "n7"}
	if g := p.startGain(&netease.Stream{Peak: 0.9}, keys); math.Abs(g-loudGain(loudness{Gain: unknownGain})) > 1e-9 {
		t.Errorf("unknown: %v", g)
	}
	p.Loud.put("n7", loudness{Gain: -2, Peak: 0.5})
	if g := p.startGain(&netease.Stream{}, keys); math.Abs(g-loudGain(loudness{Gain: -2, Peak: 0.5})) > 1e-9 {
		t.Errorf("measured before: %v", g)
	}
	if g := p.startGain(&netease.Stream{Gain: -10, Peak: 1}, [2]string{"", "n8"}); math.Abs(g-loudGain(loudness{Gain: -10, Peak: 1})) > 1e-9 {
		t.Errorf("NetEase's: %v", g)
	}
	if v, ok := p.Loud.get("n8"); !ok || v.Gain != -10 {
		t.Errorf("NetEase's not kept: %+v %v", v, ok)
	}
}

// The temporary file of a song streamed without being kept, left by an app
// that crashed, goes once untouched for an hour; a newer one stays.
func TestDropStreamSpools(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "cloudy-stream-1.part")
	fresh := filepath.Join(dir, "cloudy-stream-2.part")
	other := filepath.Join(dir, "other.part")
	for _, p := range []string{old, fresh, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-2 * time.Hour)
	os.Chtimes(old, long, long)
	os.Chtimes(other, long, long)
	dropPartsLike(dir, streamSpools, time.Hour)
	if _, err := os.Stat(old); err == nil {
		t.Error("the old spool stays")
	}
	for _, p := range []string{fresh, other} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s went", filepath.Base(p))
		}
	}
}
