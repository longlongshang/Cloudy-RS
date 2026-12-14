// Package automix runs the models of smart transitions' full tier: Beat
// This! for beats and bar lines (#394), and how they download and run, in
// a helper process (docs/automix-models.md).
//
// The arithmetic around Beat This! is a port of Folia's
// (chthollyphile/folia-major, src/services/analysis/beatThis.ts, AGPL-3.0,
// as Cloudy is), which Folia checked against the model's own Python
// inference on thirty songs: beats and downbeats F-measure 1.0. Its
// numbers are the model's contract: change none of them.
package automix

import (
	"math"
	"math/cmplx"
	"slices"
)

// The spectrogram Beat This! was trained on.
const (
	BeatRate  = 22050 // mono, at this rate
	beatFFT   = 1024
	beatHop   = 441 // 50 frames a second
	beatFPS   = float64(BeatRate) / beatHop
	melBands  = 128
	melMin    = 30.0
	melMax    = 11000.0
	logScale  = 1000.0 // inside log1p
	leastMel  = 1e-10
	chunkSize = 1500 // the frames the model takes at once: 30 s
	border    = 6    // the frames of each end of a chunk not trusted
)

// hzToMel and melToHz are Slaney's scale, torchaudio's default: linear to
// 1 kHz, logarithmic above.
func hzToMel(hz float64) float64 {
	const sp = 200.0 / 3
	if hz < 1000 {
		return hz / sp
	}
	return 1000/sp + math.Log(hz/1000)/(math.Log(6.4)/27)
}

func melToHz(mel float64) float64 {
	const sp = 200.0 / 3
	if lin := 1000 / sp; mel >= lin {
		return 1000 * math.Exp(math.Log(6.4)/27*(mel-lin))
	}
	return sp * mel
}

// A melBand is one band's weights over the FFT's bins, from its first to
// its last that is not zero.
type melBand struct {
	from int
	w    []float64
}

// filterbank lays the triangles out in hertz between corners spaced in
// mels, as torchaudio does.
var filterbank = func() []melBand {
	bins := beatFFT/2 + 1
	lo, hi := hzToMel(melMin), hzToMel(melMax)
	corner := make([]float64, melBands+2)
	for i := range corner {
		corner[i] = melToHz(lo + (hi-lo)*float64(i)/(melBands+1))
	}
	bands := make([]melBand, melBands)
	for b := range bands {
		l, c, r := corner[b], corner[b+1], corner[b+2]
		row := make([]float64, bins)
		for k := range row {
			hz := float64(k) * BeatRate / beatFFT
			var up, down float64
			if c != l {
				up = (hz - l) / (c - l)
			}
			if r != c {
				down = (r - hz) / (r - c)
			}
			row[k] = max(0, min(up, down))
		}
		from, to := 0, bins
		for from < bins && row[from] == 0 {
			from++
		}
		for to > from && row[to-1] == 0 {
			to--
		}
		bands[b] = melBand{from: from, w: row[from:to]}
	}
	return bands
}()

// hann is the periodic window, the STFT's.
var hann = func() []float64 {
	w := make([]float64, beatFFT)
	for i := range w {
		w[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/beatFFT))
	}
	return w
}()

// Mel is the log-mel spectrogram of mono at BeatRate: frames of 128 bands,
// row-major, as the model takes it.
func Mel(mono []float32) (data []float32, frames int) {
	if len(mono) == 0 {
		return nil, 0
	}
	const pad = beatFFT / 2
	padded := make([]float64, len(mono)+2*pad)
	for i := range pad {
		// Reflected without repeating the edge sample: numpy's and torch's.
		padded[i] = float64(mono[min(pad-i, len(mono)-1)])
		padded[len(padded)-1-i] = float64(mono[max(0, len(mono)-1-(pad-i))])
	}
	for i, v := range mono {
		padded[pad+i] = float64(v)
	}
	frames = (len(padded)-beatFFT)/beatHop + 1
	if frames <= 0 {
		return nil, 0
	}
	data = make([]float32, frames*melBands)
	buf := make([]complex128, beatFFT)
	mag := make([]float64, beatFFT/2+1)
	scale := 1 / math.Sqrt(beatFFT) // torchaudio's "frame_length" norm
	for f := range frames {
		at := f * beatHop
		for i := range buf {
			buf[i] = complex(padded[at+i]*hann[i], 0)
		}
		fft(buf)
		for k := range mag {
			mag[k] = cmplx.Abs(buf[k]) * scale
		}
		row := data[f*melBands : (f+1)*melBands]
		for b, band := range filterbank {
			var e float64
			for j, w := range band.w {
				e += mag[band.from+j] * w
			}
			row[b] = float32(math.Log1p(logScale * max(e, leastMel)))
		}
	}
	return data, frames
}

// fft transforms x in place; len(x) is a power of two.
func fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		step := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			w := complex(1, 0)
			for k := range size / 2 {
				a, b := x[start+k], x[start+k+size/2]*w
				x[start+k], x[start+k+size/2] = a+b, a-b
				w *= step
			}
		}
	}
}

// A chunk is up to chunkSize frames of the spectrogram the model is given
// at once, zero where it runs off either end; start is the frame of the
// whole its first row is, negative before the start.
type chunk struct {
	start, frames int
	data          []float32
}

// chunkStarts are where the chunks begin, as the model's own inference
// lays them: overlapping by twice the border, the last pulled back to end
// with the piece rather than be a stub.
func chunkStarts(frames int) []int {
	stride := chunkSize - 2*border
	var starts []int
	for s := -border; s < frames-border; s += stride {
		starts = append(starts, s)
	}
	if len(starts) == 0 {
		return []int{-border}
	}
	if frames > stride {
		starts[len(starts)-1] = frames - (chunkSize - border)
	}
	return starts
}

// chunks splits the spectrogram for the model.
func chunks(mel []float32, frames int) []chunk {
	if frames == 0 {
		return nil
	}
	var out []chunk
	for _, s := range chunkStarts(frames) {
		from, to := max(0, s), min(s+chunkSize, frames)
		left := max(0, -s)
		right := max(0, min(border, s+chunkSize-frames))
		n := left + max(0, to-from) + right
		data := make([]float32, n*melBands)
		if to > from {
			copy(data[left*melBands:], mel[from*melBands:to*melBands])
		}
		out = append(out, chunk{start: s, frames: n, data: data})
	}
	return out
}

// stitch lays the chunks' logits back into one per frame of the whole:
// each chunk's middle, the earlier winning where two overlap.
func stitch(cs []chunk, beat, down [][]float32, frames int) (b, d []float32) {
	b, d = make([]float32, frames), make([]float32, frames)
	for i := range b {
		b[i], d[i] = -1000, -1000 // under any threshold: no beat
	}
	for i := len(cs) - 1; i >= 0; i-- {
		c := cs[i]
		from, to := 0, c.frames
		if c.frames >= 2*border {
			from, to = border, c.frames-border
		}
		for k := from; k < to; k++ {
			if t := c.start + k; t >= 0 && t < frames {
				b[t], d[t] = beat[i][k], down[i][k]
			}
		}
	}
	return b, d
}

// A Grid is where the beats fall and which of them start a bar, in seconds
// from the start of what was analysed.
type Grid struct {
	Beats     []float64 `json:"beats"`
	Downbeats []float64 `json:"downbeats"`
}

// peaks are the frames whose logit is positive and the most of the seven
// around it, those a frame apart merged into their mean: Beat This!'s own
// post-processing, with no tempo or metre imposed.
func peaks(logits []float32) []int {
	var p []int
	for i, v := range logits {
		if !(v > 0) {
			continue
		}
		peak := true
		for o := -3; o <= 3 && peak; o++ {
			if j := i + o; j >= 0 && j < len(logits) && logits[j] > v {
				peak = false
			}
		}
		if peak {
			p = append(p, i)
		}
	}
	if len(p) == 0 {
		return nil
	}
	var out []int
	mean, n := float64(p[0]), 1
	for _, q := range p[1:] {
		if float64(q)-mean <= 1 {
			n++
			mean += (float64(q) - mean) / float64(n)
			continue
		}
		out = append(out, int(math.Round(mean)))
		mean, n = float64(q), 1
	}
	return append(out, int(math.Round(mean)))
}

// gridOf turns the two logit tracks into a grid, each downbeat moved onto
// the beat nearest it: a downbeat is a beat.
func gridOf(beat, down []float32) Grid {
	var g Grid
	for _, f := range peaks(beat) {
		g.Beats = append(g.Beats, float64(f)/beatFPS)
	}
	if len(g.Beats) == 0 {
		return g
	}
	for _, f := range peaks(down) {
		t := float64(f) / beatFPS
		best := g.Beats[0]
		for _, b := range g.Beats {
			if math.Abs(b-t) < math.Abs(best-t) {
				best = b
			}
		}
		if len(g.Downbeats) == 0 || !slices.Contains(g.Downbeats, best) {
			g.Downbeats = append(g.Downbeats, best)
		}
	}
	slices.Sort(g.Downbeats)
	return g
}
