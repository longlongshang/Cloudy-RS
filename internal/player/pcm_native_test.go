package player

import (
	"fmt"
	"math"
	"math/rand/v2"
	"netease-music-mygo/internal/rustcore"
	"testing"
)

// Random interleaved samples must keep their sign, channel order, scale and bit depth.
func TestRustPCM(t *testing.T) {
	if !rustcore.Active() {
		t.Skip("requires cloudy_core.dll")
	}
	rng := rand.New(rand.NewPCG(45, 89))
	for _, channels := range []int{1, 2, 6, 32} {
		for _, bits := range []int{8, 16, 24, 32, 64} {
			for _, floating := range []bool{true, false} {
				if floating && bits < 32 || !floating && bits == 64 {
					continue
				}
				for _, big := range []bool{true, false} {
					s := wavStream{wavFormat: wavFormat{channels: channels, bits: bits, rate: 44100, align: channels * bits / 8, float: floating, bigEndian: big, signed8: big}}
					in := make([]byte, 513*s.align)
					for i := range in {
						in[i] = byte(rng.Uint32())
					}
					got, want := make([]float32, 1026), make([]float32, 1026)
					s.decodeGo(in, want)
					pcm := s.nativeFormat()
					if !pcm.Decode(in, got) {
						t.Fatalf("unhandled format %+v", pcm)
					}
					for i, x := range got {
						if math.Float32bits(x) != math.Float32bits(want[i]) && !(math.IsNaN(float64(x)) && math.IsNaN(float64(want[i]))) {
							t.Fatalf("%+v at sample %d got %v want %v", pcm, i, x, want[i])
						}
					}
				}
			}
		}
	}
}

// The data offset must skip padded metadata and the optional AIFC compression description.
func TestRustPCMHeaders(t *testing.T) {
	if !rustcore.Active() {
		t.Skip("requires cloudy_core.dll")
	}
	for _, data := range [][]byte{wavFile(1, 8, false, false, 8000), wavFile(2, 24, false, true, 8000), wavFile(6, 64, true, true, 8000),
		aiffFile(1, 8, "", 8000), aiffFile(2, 16, "sowt", 8000), aiffFile(2, 32, "fl32", 8000)} {
		f, ok := rustcore.ParsePCM(data[:128], uint64(len(data)))
		if !ok || f.Rate != 8000 || f.Start+f.Length != uint64(len(data)) || f.Length != uint64(f.Channels*f.Bits*1000) {
			t.Fatalf("bad format %+v for %s", f, data[:4])
		}
	}
}

// Include ABI overhead in the timing for a block of 4096 stereo frames.
func BenchmarkPCM(b *testing.B) {
	if !rustcore.Active() {
		b.Skip("requires cloudy_core.dll")
	}
	for _, bits := range []int{16, 24, 32} {
		s := wavStream{wavFormat: wavFormat{channels: 2, bits: bits, rate: 48000, align: bits / 4}}
		pcm := s.nativeFormat()
		src, out := make([]byte, 4096*s.align), make([]float32, 8192)
		for i := range src {
			src[i] = byte(i * 69)
		}
		b.Run(fmt.Sprintf("%d/Go", bits), func(b *testing.B) {
			for b.Loop() {
				s.decodeGo(src, out)
			}
		})
		b.Run(fmt.Sprintf("%d/Rust", bits), func(b *testing.B) {
			for b.Loop() {
				if !pcm.Decode(src, out) {
					b.Fatal("decode failed")
				}
			}
		})
	}
}
