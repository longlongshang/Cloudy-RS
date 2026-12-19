package player

import (
	"fmt"
	"math"
	"sync/atomic"
	"testing"

	"netease-music-mygo/internal/rustcore"
)

type stereoFixture struct{ *tone }

func (s *stereoFixture) Read(dst []float32) (int, error) {
	start := s.at
	n, err := s.tone.Read(dst)
	for i := 0; i < n; i += 2 {
		f := float64(start + int64(i/2))
		dst[i+1] = float32(0.4*math.Sin(2*math.Pi*4321*f/s.rate) + 0.15*math.Sin(2*math.Pi*52*f/s.rate))
		if int(f)%1009 == 0 {
			dst[i] += 0.85
		}
	}
	return n, err
}

// A stereo track keeps the same samples across interrupted glides, seeks,
// short reads, bypass, all rooms and both headphone modes.
func TestRustEffectsMatchGo(t *testing.T) {
	if !rustcore.Active() {
		t.Skip("requires cloudy_core.dll")
	}
	for _, rate := range []int{22050, 44100, 48000, 96000, 192000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			t.Parallel()
			var fx atomic.Pointer[Effects]
			var glide atomic.Bool
			makeStream := func() *shaper {
				return newShaper(&stereoFixture{&tone{rate: float64(rate), hz: 998, frames: int64(rate * 20)}}, &fx, &glide)
			}
			actual, want := makeStream(), makeStream()
			if actual.native == nil || want.native == nil {
				t.Fatal("missing native state")
			}
			want.native.Close()
			want.native = nil
			defer actual.Close()
			defer want.Close()
			a, b := make([]float32, 8193), make([]float32, 8193)
			worst := 0.0
			check := func(p Effects, frames int, smooth bool) {
				t.Helper()
				fx.Store(&p)
				glide.Store(smooth)
				for i := 0; frames > 0; i++ {
					size := min(frames, []int{1, 121, 511, 512, 1179, 4096}[i%6])
					n, err := actual.Read(a[:size*2+1])
					m, refErr := want.Read(b[:size*2+1])
					if n != 2*size || n != m || err != nil || refErr != nil || actual.nativeFailed {
						t.Fatalf("read %d %d %v %v", n, m, err, refErr)
					}
					for j := range n {
						delta := math.Abs(float64(a[j]) - float64(b[j]))
						worst = max(worst, delta)
						if math.IsNaN(delta) || delta > 2e-6 {
							t.Fatalf("frame %d ch %d: Rust %g Go %g, effects %+v", frames-size+j/2, j%2, a[j], b[j], p)
						}
					}
					frames -= size
				}
			}
			p := Effects{On: true, Bass: .26, Treble: -.18, Width: .31, Vocal: .6, Depth: .3, Loudness: .4,
				Bands: [10]float64{3, -4, 2, -1, 4, 3, -5, 1, -2, 1}}
			check(p, rate/4, false)
			for i, room := range Rooms[1:] {
				p.Room = room.ID
				p.Spatial = []string{Spatial8D, Spatial360, ""}[i%3]
				p.Orbit = .8
				p.Bands[4] = -p.Bands[4]
				check(p, rate/3, i > 0)
				if i == 2 {
					if actual.SetPosition(500) != nil || want.SetPosition(500) != nil {
						t.Fatal("seek failed")
					}
					check(p, rate/4, true)
				}
			}
			check(Effects{}, 33, false)
			check(p, rate/4, true)
			p.Spatial = Spatial8D
			p.Bands[0] = -5
			check(p, rate*2+513, true)
			t.Logf("largest sample delta %.3g", worst)
		})
	}
}

// Compare equivalent post-decode blocks, including the Rust boundary and its copy.
func BenchmarkEffectChain(b *testing.B) {
	if !rustcore.Active() {
		b.Skip("requires cloudy_core.dll")
	}
	source := make([]float32, 2048)
	(&stereoFixture{&tone{hz: 380, rate: 48000, frames: 1024}}).Read(source)
	for _, mode := range []string{"EQ", "8D", "360"} {
		p := Effects{On: true, Bands: [10]float64{1, -1, 3, 0, 4, -2, 1, 2, 0, -1}, Bass: .5, Treble: .4, Width: .3, Vocal: .25}
		if mode != "EQ" {
			p.Spatial, p.Room, p.Loudness, p.Depth = Spatial8D, "room", .4, .45
			if mode == "360" {
				p.Spatial = Spatial360
			}
		}
		b.Run(mode+"/Go", func(b *testing.B) {
			s := newShaper(&tone{rate: 48000}, nil, nil)
			defer s.Close()
			out := make([]float32, len(source))
			for b.Loop() {
				copy(out, source)
				s.processGo(out, &p)
			}
		})
		b.Run(mode+"/Rust", func(b *testing.B) {
			s := rustcore.NewProcessor(48000)
			defer s.Close()
			cfg := p.nativeSettings()
			out := make([]float32, len(source))
			for b.Loop() {
				copy(out, source)
				if !s.Process(&cfg, false, out) {
					b.Fatal("failed")
				}
			}
		})
	}
}
