package player

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"netease-music-mygo/internal/automix"
)

// pcmDecoder plays pcm, two channels interleaved, at rate.
type pcmDecoder struct {
	pcm  []float32
	rate int
	at   int64
}

func (d *pcmDecoder) SampleRate() int { return d.rate }
func (d *pcmDecoder) Channels() int   { return 2 }
func (d *pcmDecoder) Len() int64      { return int64(len(d.pcm) / 2) }
func (d *pcmDecoder) SetPosition(frame int64) error {
	d.at = frame
	return nil
}
func (d *pcmDecoder) Read(dst []float32) (int, error) {
	k := min(int64(len(dst)/2), d.Len()-d.at)
	copy(dst, d.pcm[2*d.at:2*(d.at+k)])
	d.at += k
	return int(2 * k), nil
}

// stemSong is n frames of a song at rate and its stems, written under dir:
// drums, bass and vocals each a noise of their own, the other another, and
// the song their sum.
func stemSong(t *testing.T, n int64, rate int) (song []float32, stems [6][]float32, w *stemWindow) {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	for k := range stems {
		stems[k] = make([]float32, n)
		for i := range stems[k] {
			stems[k][i] = float32(math.Round((r.Float64()*0.4-0.2)*32767) / 32767)
		}
	}
	song = make([]float32, 2*n)
	for i := range n {
		for c := range 2 {
			other := r.Float64()*0.2 - 0.1
			song[2*i+int64(c)] = float32(float64(stems[c][i]+stems[2+c][i]+stems[4+c][i]) + other)
		}
	}
	path := filepath.Join(t.TempDir(), "song.stems")
	if err := writeStemsForTest(path, stems, n); err != nil {
		t.Fatal(err)
	}
	return song, stems, &stemWindow{Stems: automix.Stems{Path: path, Hop: rate / 50, Vocal: make([]float32, n/int64(rate/50)+1)}, n: n, rate: rate}
}

// layerRead plays song through a layer using p, all of it, a block at a time.
func layerRead(song []float32, rate int, p *stemPlan) []float32 {
	l := newStemLayer(&pcmDecoder{pcm: song, rate: rate})
	l.use(p)
	out := make([]float32, len(song))
	for at := 0; at < len(out); {
		k, _ := l.Read(out[at:min(len(out), at+2*333)])
		if k == 0 {
			break
		}
		at += k
	}
	return out
}

// far is a handover long done: the next song all in.
var far = handover{swap: -10, bassAt: -10, vocalIn: -10, exit: vocalExit{from: -10, to: -9}}

// Where the plan keeps every stem at full, the song comes out as it went
// in, to the sample: the other is the song less the three.
func TestStemLayerPassesSongWhole(t *testing.T) {
	const rate, n = 8000, 16000
	song, _, w := stemSong(t, n, rate)
	p := &stemPlan{w: w, from: 0, perSec: rate, wall: 1, h: far, until: n}
	out := layerRead(song, rate, p)
	for i := range song {
		if math.Abs(float64(out[i]-song[i])) > 1e-6 {
			t.Fatalf("sample %d: %v, want %v", i, out[i], song[i])
		}
	}
}

// The next song comes in stem by stem: the other rising to the swap, the
// drums at it, the vocals and the bass after.
func TestStemLayerSwaps(t *testing.T) {
	const rate, n = 8000, 40000
	song, stems, w := stemSong(t, n, rate)
	h := handover{swap: 2, bassAt: 3, vocalIn: 2.5}
	p := &stemPlan{w: w, from: 0, perSec: rate, wall: 4.5, h: h, until: n}
	out := layerRead(song, rate, p)
	near := func(i int64, d, b, o, v float64) {
		t.Helper()
		other := float64(song[2*i] - stems[0][i] - stems[2][i] - stems[4][i])
		want := d*float64(stems[0][i]) + b*float64(stems[2][i]) + o*other + v*float64(stems[4][i])
		if got := float64(out[2*i]); math.Abs(got-want) > 1e-5 {
			t.Fatalf("frame %d: %v, want %v", i, got, want)
		}
	}
	near(4000, 0, 0, 0, 0)                              // 0.5 s: none yet
	near(12000, 0, 0, math.Sin(0.7/1.2*math.Pi/2), 0)   // the other from 0.8 s
	near(15000, 0, 0, math.Sin(1.075/1.2*math.Pi/2), 0) // just before the swap
	near(17000, 1, 0, 1, 0)                             // after it
	near(21000, 1, 0, 1, math.Sin(0.125/0.5*math.Pi/2))
	near(30000, 1, 1, 1, 1)
}

// The song ending is silent past its window, until the plan lets go, and
// out of its window before the layer leaves it alone.
func TestStemLayerOutsideWindow(t *testing.T) {
	const rate, n = 8000, 16000
	song, _, w := stemSong(t, n, rate)
	w.from, w.n = 4000, 6000 // stems of frames 4000-10000 only
	l := newStemLayer(&pcmDecoder{pcm: song, rate: rate})
	l.use(&stemPlan{w: w, from: 5000, perSec: rate, wall: 0.6, out: true, h: far, until: 11000})
	buf := make([]float32, 2*n)
	l.Read(buf)
	for _, i := range []int{100, 3999, 12000} {
		if buf[2*i] != song[2*i] {
			t.Errorf("frame %d changed outside the window", i)
		}
	}
	for _, i := range []int{10000, 10999} {
		if buf[2*i] != 0 {
			t.Errorf("frame %d sounds past the ending window", i)
		}
	}
	if l.plan != nil || l.f != nil {
		t.Error("the plan kept after it ended")
	}
}

// cells is an envelope of n cells at level, with the stretches of
// from-to seconds at other levels.
func cells(n int, level float64, at ...float64) []float64 {
	e := make([]float64, n)
	for i := range e {
		e[i] = level
	}
	for k := 0; k+2 < len(at); k += 3 {
		for i := int(math.Round(at[k] / cellSec)); i < int(math.Round(at[k+1]/cellSec)) && i < n; i++ {
			e[i] = at[k+2]
		}
	}
	return e
}

// A held note is the last stretch of 1.2 s or more within 7 dB of its peak
// over the rest floor.
func TestFindSustain(t *testing.T) {
	mix := cells(200, 1)
	if s := findSustain(cells(200, 0.001), mix); s != nil {
		t.Errorf("silence held: %+v", s)
	}
	// 1 s, too short; then 0.5 at 3-5 s; then 1 s and 10 dB under it 0.5 s.
	v := cells(200, 0.001, 1, 2, 0.5, 3, 5, 0.5, 6, 7, 0.5, 7, 7.5, 0.15)
	s := findSustain(v, mix)
	if s == nil || math.Abs(s.from-3) > 1e-9 || math.Abs(s.to-5) > 1e-9 {
		t.Fatalf("held %+v, want 3-5 s", s)
	}
	if math.Abs(s.holdDB-ratioDB(0.5)) > 1e-9 {
		t.Errorf("held at %v dB", s.holdDB)
	}
}

// The vocals leave in their last rest before hardEnd, over longer the
// softer it is; with none, they recede; a note held across hardEnd is
// ridden out, unless the keys clash.
func TestPlanVocalExit(t *testing.T) {
	mix := cells(200, 1)                // 10 s
	sung := cells(200, 0.5, 4, 5, 0.01) // a rest of -40 dB at 4-5 s
	e := planVocalExit(sung, mix, 8, 1, true)
	if e.kind != exitRest || math.Abs(e.from-4.5) > 1e-9 {
		t.Fatalf("exit %+v, want the rest's last half second, at 4.5 s", e)
	}
	// -40 dB is a third of the way from -45 to -30: 0.5 + 0.7/3 s.
	if want := 4.5 + 0.5 + 0.7/3; math.Abs(e.to-want) > 1e-6 {
		t.Errorf("leaves by %v, want %v", e.to, want)
	}
	e = planVocalExit(cells(200, 0.5), mix, 8, 1, true)
	if e.kind != exitRecede || e.from != 1 || e.to != 8 {
		t.Errorf("no rest: %+v", e)
	}
	held := cells(200, 0.5, 5, 9, 0.3, 9, 10, 0.001) // a note 5-9 s
	if e = planVocalExit(held, mix, 8, 1, true); e.kind != exitRelease || math.Abs(e.from-9) > 1e-9 || math.Abs(e.to-9.5) > 1e-9 {
		t.Errorf("held: %+v", e)
	}
	if e = planVocalExit(held, mix, 8, 1, false); e.kind == exitRelease {
		t.Errorf("rode a note out over clashing keys: %+v", e)
	}
}

// The drums swap on the bar line nearest 42% of the join, or nearer its
// end; the bass a bar later; the next one's vocals a bar after the swap.
func TestPlanHandover(t *testing.T) {
	mix, vocals := cells(320, 1), cells(320, 0.5) // 16 s
	h := planHandover(16, 2, 2, []float64{0.5, 2.5, 4.5, 6.5, 8.5, 10.5, 12.5, 14.5}, vocals, mix, false, true)
	// 42% is 6.72 s; three bars from the end is 10 s: the nearer 10.5.
	if h.swap != 10.5 || h.bassAt != 12.5 || h.vocalIn != 12.5 || h.dueAt != 12.5 {
		t.Errorf("handover %+v", h)
	}
	if h.exit.kind != exitRecede || h.exit.from != 10.5 || h.exit.to != 13 {
		t.Errorf("exit %+v", h.exit)
	}
	// No bar lines: the plain target.
	if h = planHandover(16, 0, 0, nil, vocals, mix, false, true); math.Abs(h.swap-max(0.42*16, 16-3*4)) > 1e-9 {
		t.Errorf("no bars: swap %v", h.swap)
	}
	// None waiting to sing: the vocals hold to the end.
	if h = planHandover(16, 2, 2, nil, vocals, mix, false, false); h.vocalIn != 16 || h.exit.to != 16 {
		t.Errorf("no one sings: %+v", h)
	}
}

// Both sides are planned over the same join from their own frames, and
// neither where a window does not hold its side.
func TestPlanStems(t *testing.T) {
	const rate, n = 1000, 30000
	song, _, w := stemSong(t, n, rate)
	w.pcm = song
	in := &stemWindow{n: n, rate: rate}
	o, i, h := planStems(stemSide{w, 20000, rate}, stemSide{in, 1000, rate}, 8, 2, 2, []float64{1, 3, 5, 7}, false)
	if o == nil || i == nil {
		t.Fatal("no plan")
	}
	if !o.out || i.out || o.h != h || i.h != h || o.from != 20000 || i.from != 1000 || i.until != 9000 {
		t.Errorf("plans %+v / %+v", o, i)
	}
	if o, _, _ := planStems(stemSide{w, 25000, rate}, stemSide{in, 1000, rate}, 8, 2, 2, nil, false); o != nil {
		t.Error("a plan past the ending window")
	}
	if o, _, _ := planStems(stemSide{w, 20000, rate}, stemSide{in, 25000, rate}, 8, 2, 2, nil, false); o != nil {
		t.Error("a plan past the next one's window")
	}
	if o, _, _ := planStems(stemSide{w, 20000, rate}, stemSide{nil, 1000, rate}, 8, 2, 2, nil, false); o != nil {
		t.Error("a plan without the next one's stems")
	}
}

// writeStemsForTest writes stems as automix does: per frame, drums, bass
// and vocals, left and right, int16.
func writeStemsForTest(path string, s [6][]float32, n int64) error {
	buf := make([]byte, 2*automix.StemsPerFrame*n)
	for i := range n {
		for k := range automix.StemsPerFrame {
			binary.LittleEndian.PutUint16(buf[2*(int64(automix.StemsPerFrame)*i+int64(k)):], uint16(int16(math.Round(float64(s[k][i])*32767))))
		}
	}
	return os.WriteFile(path, buf, 0o644)
}
