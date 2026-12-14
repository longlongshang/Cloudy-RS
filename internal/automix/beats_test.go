package automix

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"netease-music-mygo/internal/onnx"
)

// clicks is seconds of a click track at bpm, at BeatRate: a short burst of
// noise on every beat, the first of each four louder and lower, over quiet
// noise.
func clicks(seconds, bpm float64) []float32 {
	n := int(seconds * BeatRate)
	out := make([]float32, n)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range out {
		out[i] = float32(r.NormFloat64() * 0.002)
	}
	period := 60 / bpm
	for k := 0; float64(k)*period < seconds; k++ {
		at := int(float64(k) * period * BeatRate)
		down := k%4 == 0
		for i := 0; i < BeatRate/20 && at+i < n; i++ {
			env := math.Exp(-float64(i) / (BeatRate / 200))
			v := r.NormFloat64() * 0.3
			if down {
				v = 0.8*math.Sin(2*math.Pi*60*float64(i)/BeatRate) + 0.2*v
			}
			out[at+i] += float32(v * env)
		}
	}
	return out
}

func TestMelShape(t *testing.T) {
	mono := clicks(10, 120)
	data, frames := Mel(mono)
	// center=True: one frame a hop, and one more.
	if want := len(mono)/beatHop + 1; frames != want {
		t.Fatalf("frames = %d, want %d", frames, want)
	}
	if len(data) != frames*melBands {
		t.Fatalf("len = %d", len(data))
	}
	for _, v := range data {
		if v < 0 || math.IsNaN(float64(v)) {
			t.Fatalf("value %v", v)
		}
	}
}

// TestMelMatchesFolia compares the spectrogram with the one Folia makes
// of the same sound (testdata/folia-mel.mjs, run by Node where there is
// one): Folia checked its own against the model's Python, so a match here
// carries that over.
func TestMelMatchesFolia(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	mono := clicks(10, 120)
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.f32"), filepath.Join(dir, "out.f32")
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, mono)
	if err := os.WriteFile(in, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command(node, filepath.Join("testdata", "folia-mel.mjs"), in, out).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]float32, len(raw)/4)
	binary.Read(bytes.NewReader(raw), binary.LittleEndian, want)
	got, _ := Mel(mono)
	if len(got) != len(want) {
		t.Fatalf("%d values, want %d", len(got), len(want))
	}
	var worst float64
	for i := range got {
		worst = max(worst, math.Abs(float64(got[i]-want[i])))
	}
	t.Logf("largest difference %.3g", worst)
	if worst > 1e-5 {
		t.Fatalf("largest difference %.3g", worst)
	}
}

func TestChunksCoverEveryFrame(t *testing.T) {
	for _, frames := range []int{1, 100, 1488, 1500, 2000, 4000} {
		mel := make([]float32, frames*melBands)
		for i := range frames {
			mel[i*melBands] = float32(i + 1)
		}
		cs := chunks(mel, frames)
		beat := make([][]float32, len(cs))
		for i, c := range cs {
			if c.frames > chunkSize {
				t.Fatalf("%d: chunk of %d", frames, c.frames)
			}
			beat[i] = make([]float32, c.frames)
			for k := range c.frames {
				beat[i][k] = c.data[k*melBands] // the frame it holds, +1
			}
		}
		b, _ := stitch(cs, beat, beat, frames)
		for i, v := range b {
			if v != float32(i+1) {
				t.Fatalf("%d frames: frame %d stitched as %v", frames, i, v)
			}
		}
	}
}

func TestPeaks(t *testing.T) {
	l := make([]float32, 40)
	for i := range l {
		l[i] = -5
	}
	l[5] = 2
	l[12], l[13] = 3, 3 // one beat over two frames: their mean
	l[20] = -0.5        // not positive
	l[30], l[32] = 1, 2
	if got := peaks(l); len(got) != 3 || got[0] != 5 || got[1] != 13 || got[2] != 32 {
		t.Fatalf("peaks = %v", got)
	}
}

// fMeasure is how well found matches want, beats within 70 ms counted
// once, as mir_eval does.
func fMeasure(found, want []float64) float64 {
	if len(found) == 0 || len(want) == 0 {
		return 0
	}
	used := make([]bool, len(found))
	hit := 0
	for _, w := range want {
		for i, f := range found {
			if !used[i] && math.Abs(f-w) <= 0.07 {
				used[i] = true
				hit++
				break
			}
		}
	}
	p, r := float64(hit)/float64(len(found)), float64(hit)/float64(len(want))
	if p+r == 0 {
		return 0
	}
	return 2 * p * r / (p + r)
}

// The model itself, where ORT_LIB names onnxruntime's library and
// BEAT_MODEL Beat This!'s final0.onnx.
func modelForTest(t *testing.T) *beatModel {
	lib, model := os.Getenv("ORT_LIB"), os.Getenv("BEAT_MODEL")
	if lib == "" || model == "" {
		t.Skip("ORT_LIB and BEAT_MODEL not set")
	}
	if err := onnx.Load(lib); err != nil {
		t.Fatal(err)
	}
	m, err := openBeatModel(model, Threads())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.close)
	return m
}

func TestBeatModelFindsClicks(t *testing.T) {
	m := modelForTest(t)
	for _, c := range []struct{ seconds, bpm float64 }{{20, 120}, {30, 100}, {45, 128}} {
		g, err := m.beats(clicks(c.seconds, c.bpm))
		if err != nil {
			t.Fatal(err)
		}
		var want []float64
		for k := 0; float64(k)*60/c.bpm < c.seconds; k++ {
			want = append(want, float64(k)*60/c.bpm)
		}
		// Clicks are not music: the model may hear one past the end,
		// and their accents are no bar line it trusts. The beats must
		// be there, and the bar lines on them.
		fb := fMeasure(g.Beats, want)
		t.Logf("%v s at %v: %d beats F %.3f, %d downbeats", c.seconds, c.bpm, len(g.Beats), fb, len(g.Downbeats))
		if fb < 0.98 {
			t.Errorf("beats F %.3f: %v", fb, g.Beats)
		}
		for _, d := range g.Downbeats {
			if !slices.Contains(g.Beats, d) {
				t.Errorf("downbeat %v is no beat", d)
			}
		}
	}
}

// TestHelperServes runs Serve as the helper does, through its messages.
func TestHelperServes(t *testing.T) {
	lib, model := os.Getenv("ORT_LIB"), os.Getenv("BEAT_MODEL")
	if lib == "" || model == "" {
		t.Skip("ORT_LIB and BEAT_MODEL not set")
	}
	dir := t.TempDir()
	if err := os.Link(model, filepath.Join(dir, beatFile.Name)); err != nil {
		t.Skip(err)
	}
	var in bytes.Buffer
	w := bufio.NewWriter(&in)
	mono := clicks(20, 120)
	writeMessage(w, request{Op: "beats", N: len(mono)}, mono)
	writeMessage(w, request{Op: "nothing"}, nil)
	var out bytes.Buffer
	if err := Serve([]string{"cloudy", HelperFlag, lib, dir, "2"}, &in, &out); err != nil {
		t.Fatal(err)
	}
	var res response
	if _, err := readFrame(&out, &res, func() int { return res.N }); err != nil || res.Grid == nil || len(res.Grid.Beats) < 30 {
		t.Fatalf("%v %+v", err, res)
	}
	res = response{}
	if _, err := readFrame(&out, &res, func() int { return res.N }); err != nil || res.Err == "" {
		t.Fatalf("%v %+v", err, res)
	}
}

// TestAnalyzerRunsHelper starts the app's executable, HELPER_EXE, as the
// helper, and asks it twice: the second goes to the same process.
func TestAnalyzerRunsHelper(t *testing.T) {
	exe, lib, model := os.Getenv("HELPER_EXE"), os.Getenv("ORT_LIB"), os.Getenv("BEAT_MODEL")
	if exe == "" || lib == "" || model == "" {
		t.Skip("HELPER_EXE, ORT_LIB and BEAT_MODEL not set")
	}
	dir := t.TempDir()
	if err := os.Link(model, filepath.Join(dir, beatFile.Name)); err != nil {
		t.Skip(err)
	}
	a := NewAnalyzer(exe, lib, dir)
	defer a.Close()
	for range 2 {
		g, err := a.Beats(t.Context(), clicks(20, 120))
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Beats) < 38 {
			t.Fatalf("%d beats", len(g.Beats))
		}
	}
	pid := a.cmd.Process.Pid
	// A helper gone is started again.
	a.mu.Lock()
	a.cmd.Process.Kill()
	a.cmd.Wait()
	a.mu.Unlock()
	if _, err := a.Beats(t.Context(), clicks(20, 120)); err != nil || a.cmd.Process.Pid == pid {
		t.Fatalf("not started again: %v", err)
	}
}

// The helper parts stems too, writing them where it is told (HELPER_EXE,
// ORT_LIB, DEMUCS_DIR).
func TestAnalyzerPartsStems(t *testing.T) {
	exe, lib, dir := os.Getenv("HELPER_EXE"), os.Getenv("ORT_LIB"), os.Getenv("DEMUCS_DIR")
	if exe == "" || lib == "" || dir == "" {
		t.Skip("HELPER_EXE, ORT_LIB and DEMUCS_DIR not set")
	}
	a := NewAnalyzer(exe, lib, dir)
	defer a.Close()
	mono := clicks(10, 120)
	pcm := make([]float32, 0, 4*len(mono))
	for _, v := range NewResampler(BeatRate, 1, 48000).Push(nil, mono) {
		pcm = append(pcm, v, v)
	}
	path := filepath.Join(t.TempDir(), "a.stems")
	s, err := a.Stems(t.Context(), pcm, 48000, path)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Size() != int64(len(pcm)/2*StemsPerFrame*2) || s.Path != path || len(s.Vocal) == 0 {
		t.Fatalf("stems %v, file %v: %v", s.Path, fi, err)
	}
}
