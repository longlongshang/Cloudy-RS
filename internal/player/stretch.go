package player

import (
	"io"
	"math"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/audio"
)

// A stretch plays a decoder faster or slower without changing its pitch,
// for episodes heard at 1.5 times: the audio player's own speed plays a
// record faster, a voice an octave higher at twice. It cuts the sound
// into overlapping pieces and lays them down closer together or further
// apart (WSOLA): each piece is taken where it best continues the one
// before, near where the speed says, so that no wave breaks between them.
//
// Its frames are of the time heard: frame f of it is frame f*speed of
// the decoder, from the start, at the speed set by its last SetPosition.
// A song at speed 1 can also be bent to another speed from a frame on, as
// it ends into a song of another tempo: from there frame f of it is frame
// bentIn+(f-bentOut)*speed of the decoder. It slides there over a glide of
// frames, its speed moving evenly with them, as a DJ rides a tempo fader:
// over n frames from 1 to speed the decoder moves on n*(1+speed)/2.
type stretch struct {
	audio.Decoder
	speed float64
	next  atomic.Uint64 // the speed asked for, as math.Float64bits; it applies at SetPosition

	// From frame baseOut of it on, it plays the decoder's from baseIn at
	// speed; outPos is the frame of it read next, inPos the decoder's
	// while it passes the decoder through.
	baseOut, baseIn int64
	outPos, inPos   int64
	bendMu          sync.Mutex
	bendAt          int64 // the frame of it from which it slides to bendTo, -1 for none
	bendTo          float64
	bendGlide       int64 // over how many frames of it

	// While it slides: from frame glideFrom of it over glideN to glideTo;
	// laid is the frame of it the next piece starts at.
	glideFrom, glideN int64
	glideTo           float64
	laid              int64

	in      []float32 // stereo frames of the decoder from inStart
	inStart int64
	eof     bool
	ana     float64 // where the next piece would start at the speed, in the decoder's frames
	prev    int64   // where the last piece did start, -1 before the first
	acc     []float32
	out     []float32 // ready to be read
	window  []float32
	scratch []float32
}

const (
	stretchN     = 1024         // frames a piece
	stretchHop   = stretchN / 2 // frames between pieces laid down
	stretchSeek  = 160          // how far from where the speed says a piece may start
	stretchMatch = stretchN / 2 // frames compared to find where it best continues
	stretchStep  = 2            // of which every second
)

func newStretch(d audio.Decoder, speed float64) *stretch {
	s := &stretch{Decoder: d, speed: speed, prev: -1, bendAt: -1}
	s.next.Store(math.Float64bits(speed))
	s.window = make([]float32, stretchN)
	for i := range s.window {
		// Periodic Hann: windows half a piece apart sum to one.
		s.window[i] = float32(0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/stretchN))
	}
	s.acc = make([]float32, 2*stretchN)
	s.scratch = make([]float32, 2*4096)
	return s
}

// setSpeed asks for another speed, heard from the next SetPosition.
func (s *stretch) setSpeed(speed float64) { s.next.Store(math.Float64bits(speed)) }

func (s *stretch) Channels() int { return 2 }

func (s *stretch) Len() int64 {
	n := s.Decoder.Len()
	if n < 0 || s.speed == 1 && s.baseOut == s.baseIn {
		return n
	}
	return s.baseOut + int64(float64(n-s.baseIn)/s.speed)
}

func (s *stretch) SetPosition(frame int64) error {
	s.speed = math.Float64frombits(s.next.Load())
	at := int64(float64(frame) * s.speed)
	s.in, s.inStart, s.eof = s.in[:0], at, false
	s.ana, s.prev = float64(at), -1
	clear(s.acc)
	s.out = s.out[:0]
	s.baseOut, s.baseIn, s.outPos, s.inPos = frame, at, frame, at
	s.glideN = 0 // a slide under way was of where it was
	return s.Decoder.SetPosition(at)
}

// bend has it slide from speed 1 to speed over glide frames from its frame
// on, or from the next frame read if that was read: the song ending bent
// onto the tempo of the next. Only from speed 1, and only until a
// SetPosition, which plays at the speed set again.
func (s *stretch) bend(frame, glide int64, speed float64) {
	s.bendMu.Lock()
	defer s.bendMu.Unlock()
	if speed == 1 || !(speed > 0) {
		s.bendAt = -1
		return
	}
	s.bendAt, s.bendTo, s.bendGlide = frame, speed, max(0, glide)
}

// glideSpeed is the speed of the piece laid next while it slides: of its
// middle, so the frames passed over add up to the glide's.
func (s *stretch) glideSpeed() float64 {
	u := (float64(s.laid-s.glideFrom) + stretchHop/2) / float64(s.glideN)
	return 1 + (s.glideTo-1)*min(max(u, 0), 1)
}

// unbend lets go of a bend not yet reached.
func (s *stretch) unbend() { s.bend(0, 0, 1) }

// bendHistory is how much of the decoder a bend keeps as it passes it
// through, for the first piece after it to be looked for behind where it
// starts: half a piece and the seek, with room.
const bendHistory = 2 * stretchN

// startBend goes on from the frame of the decoder passed through last at
// speed, as though the pieces before had been laid down at speed 1: the
// second half of the last of them is in the overlap, so that the first
// laid down at speed continues the sound without a seam.
func (s *stretch) startBend(speed float64, glide int64) {
	x := s.inPos
	if s.inStart+int64(len(s.in)/2) != x {
		// No history: a piece is looked for only ahead.
		s.in, s.inStart = s.in[:0], x
	}
	s.eof = false
	s.speed = speed
	s.baseOut, s.baseIn = s.outPos, x
	s.laid, s.glideN = s.outPos, 0
	if glide > 0 {
		s.glideFrom, s.glideN, s.glideTo = s.outPos, glide, speed
		s.speed = s.glideSpeed()
	}
	s.have(x + stretchN)
	clear(s.acc)
	for i := range int64(stretchHop) {
		w := s.window[stretchHop+i]
		s.acc[2*i] = w * s.at(x+i, 0)
		s.acc[2*i+1] = w * s.at(x+i, 1)
	}
	s.prev = x - stretchHop
	s.ana = float64(x-stretchHop) + stretchHop*speed
	s.out = s.out[:0]
}

func (s *stretch) Close() error {
	if c, ok := s.Decoder.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (s *stretch) Read(dst []float32) (int, error) {
	dst = dst[:len(dst)/2*2]
	s.bendMu.Lock()
	at, to, glide := s.bendAt, s.bendTo, s.bendGlide
	if at >= 0 && s.speed == 1 && s.outPos >= at {
		s.bendAt = -1
	}
	s.bendMu.Unlock()
	if at >= 0 && s.speed == 1 {
		if s.outPos >= at {
			s.startBend(to, glide)
		} else if left := at - s.outPos; left < int64(len(dst)/2) {
			// Up to the bend, and no further.
			dst = dst[:2*left]
		}
	}
	if s.speed == 1 {
		n, err := s.Decoder.Read(dst)
		n -= n % 2
		if at >= 0 {
			s.keep(dst[:n])
		}
		s.outPos += int64(n / 2)
		s.inPos += int64(n / 2)
		return n, err
	}
	for len(s.out) < len(dst) {
		if !s.piece() {
			break
		}
	}
	n := copy(dst, s.out)
	s.out = s.out[n:]
	s.outPos += int64(n / 2)
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// keep keeps the last of what passed through, ending at the decoder's
// frame inPos, for a bend to start from.
func (s *stretch) keep(frames []float32) {
	if s.inStart+int64(len(s.in)/2) != s.inPos {
		s.in, s.inStart = s.in[:0], s.inPos
	}
	s.in = append(s.in, frames...)
	if drop := len(s.in)/2 - bendHistory; drop > 0 {
		s.in = append(s.in[:0], s.in[2*drop:]...)
		s.inStart += int64(drop)
	}
}

// have reads the decoder until frame end is in, or it ends.
func (s *stretch) have(end int64) error {
	for !s.eof && s.inStart+int64(len(s.in)/2) < end {
		n, err := s.Decoder.Read(s.scratch)
		s.in = append(s.in, s.scratch[:n]...)
		if err == io.EOF {
			s.eof = true
		} else if err != nil {
			return err
		}
	}
	return nil
}

// at returns the stereo sample i frames into the decoder, zero past what
// it gave.
func (s *stretch) at(frame int64, ch int) float32 {
	i := (frame-s.inStart)*2 + int64(ch)
	if i < 0 || i >= int64(len(s.in)) {
		return 0
	}
	return s.in[i]
}

// piece lays down the next piece, and reports whether there was one.
func (s *stretch) piece() bool {
	nominal := int64(math.Round(s.ana))
	if err := s.have(nominal + stretchSeek + stretchN); err != nil {
		return false
	}
	if s.eof && nominal >= s.inStart+int64(len(s.in)/2) {
		// Nothing more: what is still in the overlap goes out.
		if s.prev >= 0 {
			s.out = append(s.out, s.acc[:2*stretchHop]...)
			s.prev = -1
			clear(s.acc)
			return true
		}
		return false
	}
	start := nominal
	if s.prev >= 0 {
		// Where the piece before would have gone on: the piece taken is
		// the one near nominal that sounds most like it.
		natural := s.prev + stretchHop
		s.have(natural + stretchN)
		best, bestScore := int64(0), math.Inf(-1)
		lo := max(-stretchSeek, s.inStart-nominal)
		for d := lo; d <= stretchSeek; d++ {
			var dot, energy float64
			for k := int64(0); k < stretchMatch; k += stretchStep {
				x := float64(s.at(nominal+d+k, 0) + s.at(nominal+d+k, 1))
				y := float64(s.at(natural+k, 0) + s.at(natural+k, 1))
				dot += x * y
				energy += x * x
			}
			score := dot / math.Sqrt(energy+1e-9)
			if score > bestScore {
				best, bestScore = d, score
			}
		}
		start = nominal + best
	}
	for i := range int64(stretchN) {
		w := s.window[i]
		s.acc[2*i] += w * s.at(start+i, 0)
		s.acc[2*i+1] += w * s.at(start+i, 1)
	}
	s.out = append(s.out, s.acc[:2*stretchHop]...)
	copy(s.acc, s.acc[2*stretchHop:])
	clear(s.acc[2*(stretchN-stretchHop):])
	s.prev = start
	s.ana += stretchHop * s.speed
	s.laid += stretchHop
	if s.glideN > 0 {
		if s.laid >= s.glideFrom+s.glideN {
			// There: on at its speed from here, as though from here bent.
			s.speed, s.glideN = s.glideTo, 0
			s.baseOut, s.baseIn = s.laid, int64(math.Round(s.ana))
		} else {
			s.speed = s.glideSpeed()
		}
	}
	// What no later piece can reach goes.
	keep := min(s.prev, int64(math.Round(s.ana))-stretchSeek)
	if drop := keep - s.inStart; drop > 0 && int(drop)*2 <= len(s.in) {
		s.in = append(s.in[:0], s.in[drop*2:]...)
		s.inStart = keep
	}
	return true
}
