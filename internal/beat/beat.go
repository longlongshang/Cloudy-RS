// Package beat finds the beats in a recording: where each one falls,
// which of them start the bars, and how fast the music is going.
//
// A [Scan] takes a recording's frames as they are read and gives a
// [Result] when they run out, so the beats come out of the same pass
// over a file that draws its waveform:
//
//	s := beat.NewScan(rate)
//	for {
//		n, err := song.Read(buf)
//		s.Write(buf[:2*n])
//		...
//	}
//	r := s.Done()
//	m := r.Map(0) // the recording's musical time
//
// The beats come from the sound's onsets: the recording is taken in
// short windows a hundredth of a second apart, each window's loudness
// measured in forty bands of pitch, and the rises from one window to
// the next added up. Music beats where that rises.
//
// How far apart the beats are is found by how well those rises line up
// with themselves a given distance later, weighed towards a tempo near
// 130, which is what keeps a track at 140 from being read as one at 70.
// Where the beats fall is then chosen all at once, over the whole
// recording, as the run of beats catching the most onset strength while
// staying near a beat apart — so a few bars of silence do not throw the
// beat off, and a recording that drifts is followed rather than lost.
//
// What it is good at and what it is not: a recording made to a grid
// comes back right, and one that speeds up or slows down as a band does
// is followed. A recording in free time is not, and says so through
// [Result.Confidence]. Nothing here hears a time signature, so the
// beats in a bar are told to it rather than found.
package beat

import (
	"math"
	"math/cmplx"
	"slices"
	"time"
)

// Bands is how many bands of pitch the onsets are measured in, evenly
// by octaves.
const Bands = 40

// BandLow and BandHigh are the pitches those bands span.
const (
	BandLow  = 30.0
	BandHigh = 10000.0
)

// floor is the quietest a band is counted as, about -90 dB.
var floor = math.Pow(10, -90.0/20)

// BassTop is the top of the bands counted again on their own, since it
// is the bass drum that says which beat starts a bar.
const BassTop = 150.0

// DefaultMinBPM and DefaultMaxBPM are the tempos a scan looks between
// when it is told no others: wide enough for a ballad and for drum and
// bass, narrow enough that the halves and doubles outside it cannot win.
const (
	DefaultMinBPM = 70.0
	DefaultMaxBPM = 180.0
)

// DefaultPerBar is the beats in a bar a scan counts in when it is told
// no others.
const DefaultPerBar = 4

// DefaultRate is the sample rate taken where a caller gives none: the rate of
// a compact disc, which the follower is given anyway.
const DefaultRate = 44100

type detector struct {
	rate      int
	hop, size int
	fft       *FFT
	window    []float64
	// ring holds the last size frames, mono, filled to n, and since
	// counts the frames since the last column.
	ring  []float64
	n     int
	since int
	x     []complex128
	// bands are the bins each band of pitch spans, and bass how many of
	// them are counted as the bass.
	bands [Bands][2]int
	bass  int
	// last is the band levels of the column before, in decibels.
	last [Bands]float64
	// warm counts the columns taken so far. Until a window holds
	// nothing but the recording itself, what rises in it is the
	// recording starting rather than anything in it.
	warm int
}

// newDetector returns a detector of sound at rate, its columns about
// every ten milliseconds, each over a window four times as long.
func newDetector(rate int) *detector {
	if rate <= 0 {
		rate = DefaultRate
	}
	hop := 1
	for hop*100 < rate {
		hop *= 2
	}
	size := 4 * hop
	s := &detector{rate: rate, hop: hop, size: size, fft: NewFFT(size),
		window: make([]float64, size), ring: make([]float64, size), x: make([]complex128, size)}
	for i := range s.window {
		s.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(size))
	}
	bin := func(hz float64) float64 { return hz * float64(size) / float64(rate) }
	top := min(BandHigh, 0.45*float64(rate))
	// No bin is counted twice. At the bottom a bin is wider than a band,
	// and several bands would land on the same one and count its rise
	// several times over; the first takes it and the rest stay empty.
	next := 0
	for b := range Bands {
		lo := int(math.Round(bin(BandLow * math.Pow(top/BandLow, float64(b)/Bands))))
		hi := int(math.Round(bin(BandLow * math.Pow(top/BandLow, float64(b+1)/Bands))))
		b0 := min(max(lo, next), size/2)
		b1 := min(max(hi, lo+1), size/2)
		if b1 <= b0 {
			b1 = b0
		}
		s.bands[b] = [2]int{b0, b1}
		next = b1
		if BandLow*math.Pow(top/BandLow, float64(b+1)/Bands) <= BassTop {
			s.bass = b + 1
		}
	}
	// Half a window of silence first, so the second column is centred on
	// the first frame. The first three columns each hear some of that
	// silence; see edge.
	s.n = size / 2
	return s
}

// fps is how many columns fall in a second.
func (s *detector) fps() float64 { return float64(s.rate) / float64(s.hop) }

// write takes frames, interleaved stereo, calling column with each
// column's rise, all over and in the bass, as one is taken.
func (s *detector) write(frames []float32, column func(all, bass float32)) {
	for i := 0; i+1 < len(frames); i += 2 {
		s.ring[s.n%s.size] = float64(frames[i]+frames[i+1]) / 2
		s.n++
		s.since++
		if s.since == s.hop {
			s.since = 0
			column(s.column())
		}
	}
}

// column measures the last window's bands, and returns how far they
// rose, all over and in the bass.
func (s *detector) column() (rise, bassRise float32) {
	for i := range s.size {
		s.x[i] = complex(s.ring[(s.n+i)%s.size]*s.window[i], 0)
	}
	s.fft.Transform(s.x)
	// A full-scale sine is a magnitude of a quarter of the size,
	// through the window.
	norm := 4.0 / float64(s.size)
	var all, bass float64
	for b, span := range &s.bands {
		var sum float64
		for k := span[0]; k < span[1]; k++ {
			sum += cmplx.Abs(s.x[k])
		}
		// Below about -90 dB is silence. Without a floor, sound rising
		// out of digital silence would count tens of decibels of rise
		// that nobody hears.
		db := 20 * math.Log10(max(sum*norm, floor))
		// Only a rise counts: a band falling silent is not an onset,
		// and counting it would make every note's end a beat.
		up := db - s.last[b]
		s.last[b] = db
		if up <= 0 {
			continue
		}
		all += up
		if b < s.bass {
			bass += up
		}
	}
	s.warm++
	if s.warm <= s.edge() {
		all, bass = 0, 0
	}
	return float32(all), float32(bass)
}

// edge is how many columns at each end of a recording hear its start or
// its end in their window, rather than only what is in it. A window is
// four columns long, so three columns hear each end.
func (s *detector) edge() int { return s.size/s.hop - 1 }

// middle is how long a beat lasts in a recording: the middle of the
// gaps between the beats, and then the mean of every gap near it. The
// middle alone is steady against a passage at another tempo but no
// finer than the columns; the mean of the gaps around it is as fine as
// the beats are.
func middle(beats []time.Duration) time.Duration {
	gaps := make([]time.Duration, len(beats)-1)
	for i := range gaps {
		gaps[i] = beats[i+1] - beats[i]
	}
	slices.Sort(gaps)
	mid := gaps[len(gaps)/2]
	var sum, n time.Duration
	for _, g := range gaps {
		if 10*(g-mid) < mid && 10*(mid-g) < mid {
			sum += g
			n++
		}
	}
	if n == 0 {
		return mid
	}
	return sum / n
}
