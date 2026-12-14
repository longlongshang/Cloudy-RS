package automix

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"

	"netease-music-mygo/internal/onnx"
)

// HTDemucs parts a stretch of a song into its drums, bass, other and
// vocals (#395). The model is itamiArika/htdemucs-int8-memory's split3: the
// network cut in three graphs run one after another, each keeping only what
// the next needs, which brings ONNX Runtime's peak for one segment from
// 2.6 GB (the whole fp16 graph) to about 1.2 GB.
const (
	StemRate   = 44100  // the rate the model hears
	stemSeg    = 343980 // the frames of one segment, fixed in the graph
	stemStride = stemSeg * 3 / 4
	// StemHop is how many frames of the song a step of the vocals'
	// envelope is: 20 ms at 44.1 kHz, scaled to the song's rate.
	stemHopTime = 0.02
)

// What a stem file holds, per frame of the song: drums, bass and vocals,
// left and right, as int16. The other is what the song is besides; the
// player takes it as the song less the three, so that the four always sum
// to the song as it is.
const StemsPerFrame = 6

// A part is one of the graphs, the values it takes and those it gives.
type part struct {
	File    string   `json:"file"`
	Inputs  []string `json:"inputs"`
	Outputs []string `json:"outputs"`
}

// demucsModel runs the parts.
type demucsModel struct {
	parts []part
	s     []*onnx.Session
}

func openDemucs(dir string, threads int) (*demucsModel, error) {
	b, err := os.ReadFile(filepath.Join(dir, partsFile.Name))
	if err != nil {
		return nil, err
	}
	m := &demucsModel{}
	if err := json.Unmarshal(b, &m.parts); err != nil {
		return nil, err
	}
	if len(m.parts) == 0 {
		return nil, errors.New("automix: no parts")
	}
	for _, p := range m.parts {
		s, err := onnx.Open(filepath.Join(dir, stemPrefix+p.File), onnx.Options{Threads: threads, Lean: true})
		if err != nil {
			m.close()
			return nil, err
		}
		m.s = append(m.s, s)
	}
	return m, nil
}

func (m *demucsModel) close() {
	for _, s := range m.s {
		s.Close()
	}
	m.s = nil
}

// segment parts one segment, left then right, stemSeg frames each, into
// the four stems: drums, bass, other, vocals, each left then right.
func (m *demucsModel) segment(mix []float32) ([]float32, error) {
	in, err := onnx.NewValue(onnx.Tensor{Shape: []int64{1, 2, stemSeg}, Data: mix})
	if err != nil {
		return nil, err
	}
	vals := map[string]*onnx.Value{"mix": in}
	defer func() {
		for _, v := range vals {
			v.Release()
		}
	}()
	for i, p := range m.parts {
		ins := make([]*onnx.Value, len(p.Inputs))
		for k, name := range p.Inputs {
			if ins[k] = vals[name]; ins[k] == nil {
				return nil, errors.New("automix: no " + name)
			}
		}
		outs, err := m.s[i].RunValues(p.Inputs, ins, p.Outputs)
		if err != nil {
			return nil, err
		}
		// What came before is spent: only what this part gave goes on.
		for _, v := range vals {
			v.Release()
		}
		vals = map[string]*onnx.Value{}
		for k, name := range p.Outputs {
			vals[name] = outs[k]
		}
	}
	out := vals["stems"]
	if out == nil {
		return nil, errors.New("automix: no stems")
	}
	t, err := out.Tensor()
	if err != nil {
		return nil, err
	}
	if len(t.Data) != 4*2*stemSeg {
		return nil, errors.New("automix: stems of another shape")
	}
	return t.Data, nil
}

// segWeight is how much a frame of a segment counts where segments
// overlap: a triangle, as Demucs's own apply_model weighs them.
var segWeight = func() []float32 {
	w := make([]float32, stemSeg)
	for i := range w {
		w[i] = float32(min(i+1, stemSeg-i))
	}
	return w
}()

// separate parts left and right, n frames each at StemRate, into drums,
// bass and vocals, each left then right: the segments laid over each other
// by a quarter, as Demucs does.
func (m *demucsModel) separate(left, right []float32) ([6][]float32, error) {
	n := len(left)
	var acc [6][]float32
	for k := range acc {
		acc[k] = make([]float32, n)
	}
	sum := make([]float32, n)
	mix := make([]float32, 2*stemSeg)
	for at := 0; ; at += stemStride {
		clear(mix)
		copy(mix[:stemSeg], left[at:min(n, at+stemSeg)])
		copy(mix[stemSeg:], right[at:min(n, at+stemSeg)])
		stems, err := m.segment(mix)
		if err != nil {
			return acc, err
		}
		// drums, bass, vocals: stems 0, 1 and 3.
		for k, s := range [3]int{0, 1, 3} {
			for c := range 2 {
				src := stems[(2*s+c)*stemSeg:]
				dst := acc[2*k+c]
				for i := 0; i < stemSeg && at+i < n; i++ {
					dst[at+i] += src[i] * segWeight[i]
				}
			}
		}
		for i := 0; i < stemSeg && at+i < n; i++ {
			sum[at+i] += segWeight[i]
		}
		if at+stemSeg >= n {
			break
		}
	}
	for k := range acc {
		for i, w := range sum {
			acc[k][i] /= w
		}
	}
	return acc, nil
}

// resampleTo is x at rate from, at rate to, n samples long.
func resampleTo(x []float32, from, to, n int) []float32 {
	if from == to {
		out := make([]float32, n)
		copy(out, x)
		return out
	}
	r := NewResampler(from, 1, to)
	// Silence after, for the filter to reach the last of x.
	out := r.Push(make([]float32, 0, n+64), x)
	out = r.Push(out, make([]float32, r.half+2))
	if len(out) < n {
		out = append(out, make([]float32, n-len(out))...)
	}
	return out[:n]
}

// Stems is what a stretch of a song was parted into: the file of its
// stems, and the vocals' level every Hop frames, in dB of full scale.
type Stems struct {
	Path  string    `json:"path"`
	Hop   int       `json:"hop"`
	Vocal []float32 `json:"vocal"`
}

// stems parts pcm, n frames of two channels interleaved at rate, writes
// its drums, bass and vocals to path and returns where its vocals are.
func (m *demucsModel) stems(pcm []float32, rate int, path string) (Stems, error) {
	n := len(pcm) / 2
	if n == 0 || rate <= 0 {
		return Stems{}, errors.New("automix: nothing to part")
	}
	l, r := make([]float32, n), make([]float32, n)
	for i := range n {
		l[i], r[i] = pcm[2*i], pcm[2*i+1]
	}
	at := int(math.Round(float64(n) * StemRate / float64(rate)))
	parts, err := m.separate(resampleTo(l, rate, StemRate, at), resampleTo(r, rate, StemRate, at))
	if err != nil {
		return Stems{}, err
	}
	var back [6][]float32
	for k := range parts {
		back[k] = resampleTo(parts[k], StemRate, rate, n)
	}
	if err := writeStems(path, back, n); err != nil {
		return Stems{}, err
	}
	hop := max(1, int(math.Round(stemHopTime*float64(rate))))
	var vocal []float32
	for i := 0; i < n; i += hop {
		var e float64
		k := 0
		for j := i; j < min(n, i+hop); j++ {
			e += float64(back[4][j])*float64(back[4][j]) + float64(back[5][j])*float64(back[5][j])
			k += 2
		}
		vocal = append(vocal, float32(10*math.Log10(e/float64(k)+1e-12)))
	}
	return Stems{Path: path, Hop: hop, Vocal: vocal}, nil
}

// writeStems writes the stems frame by frame, through a file beside path
// renamed onto it once whole.
func writeStems(path string, s [6][]float32, n int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	buf := make([]byte, 2*StemsPerFrame*n)
	for i := range n {
		for k := range StemsPerFrame {
			v := max(-1, min(1, s[k][i]))
			binary.LittleEndian.PutUint16(buf[2*(StemsPerFrame*i+k):], uint16(int16(math.Round(float64(v)*32767))))
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
