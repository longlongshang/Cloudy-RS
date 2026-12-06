package player

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
)

// dsdTone is a second of a 1 kHz tone at amplitude 0.5, as DSD64: what a
// second-order delta-sigma modulator makes of it, one bit a sample, for
// each of two channels.
func dsdTone() [][]bool {
	const rate = 2822400
	out := make([][]bool, 2)
	for c := range out {
		var i1, i2 float64
		bits := make([]bool, rate)
		for n := range bits {
			x := 0.5 * math.Sin(2*math.Pi*1000*float64(n)/rate)
			y := -1.0
			if i2 >= 0 {
				y = 1
			}
			i1 += x - y
			i2 += i1 - y
			bits[n] = y > 0
		}
		out[c] = bits
	}
	return out
}

func packBits(bits []bool, lsbFirst bool) []byte {
	b := make([]byte, (len(bits)+7)/8)
	for i, on := range bits {
		if !on {
			continue
		}
		if lsbFirst {
			b[i/8] |= 1 << (i % 8)
		} else {
			b[i/8] |= 0x80 >> (i % 8)
		}
	}
	return b
}

func dsfFile(ch [][]bool) []byte {
	const block = 4096
	data := [][]byte{packBits(ch[0], true), packBits(ch[1], true)}
	per := (len(data[0]) + block - 1) / block * block
	var body bytes.Buffer
	for g := 0; g < per; g += block {
		for _, d := range data {
			chunk := make([]byte, block)
			if g < len(d) {
				copy(chunk, d[g:])
			}
			body.Write(chunk)
		}
	}
	le := binary.LittleEndian
	var f bytes.Buffer
	f.WriteString("DSD ")
	binary.Write(&f, le, uint64(28))
	binary.Write(&f, le, uint64(28+52+12+body.Len()))
	binary.Write(&f, le, uint64(0))
	f.WriteString("fmt ")
	binary.Write(&f, le, uint64(52))
	for _, v := range []uint32{1, 0, 2, 2, 2822400, 1} {
		binary.Write(&f, le, v)
	}
	binary.Write(&f, le, uint64(len(ch[0])))
	binary.Write(&f, le, uint32(block))
	binary.Write(&f, le, uint32(0))
	f.WriteString("data")
	binary.Write(&f, le, uint64(12+body.Len()))
	f.Write(body.Bytes())
	return f.Bytes()
}

func dffFile(ch [][]bool) []byte {
	be := binary.BigEndian
	l, r := packBits(ch[0], false), packBits(ch[1], false)
	sound := make([]byte, 0, 2*len(l))
	for i := range l {
		sound = append(sound, l[i], r[i])
	}
	var prop bytes.Buffer
	prop.WriteString("SND ")
	prop.WriteString("FS  ")
	binary.Write(&prop, be, uint64(4))
	binary.Write(&prop, be, uint32(2822400))
	prop.WriteString("CHNL")
	binary.Write(&prop, be, uint64(10))
	binary.Write(&prop, be, uint16(2))
	prop.WriteString("SLFTSRGT")
	prop.WriteString("CMPR")
	binary.Write(&prop, be, uint64(7))
	prop.WriteString("DSD ")
	prop.WriteByte(2)
	prop.WriteString("DS")
	prop.WriteByte(0) // alignment byte, outside the property payload
	var body bytes.Buffer
	body.WriteString("DSD ")
	body.WriteString("PROP")
	binary.Write(&body, be, uint64(prop.Len()))
	body.Write(prop.Bytes())
	body.WriteString("DSD ")
	binary.Write(&body, be, uint64(len(sound)))
	body.Write(sound)
	var f bytes.Buffer
	f.WriteString("FRM8")
	binary.Write(&f, be, uint64(body.Len()))
	f.Write(body.Bytes())
	return f.Bytes()
}

func decodeTone(t *testing.T, s stream) (frames, crossings int, power float64) {
	t.Helper()
	buf := make([]float32, 4096)
	prev := float32(0)
	for {
		n, err := s.Read(buf)
		for i := 0; i+1 < n; i += 2 {
			v := buf[i]
			if (v >= 0) != (prev >= 0) {
				crossings++
			}
			prev = v
			power += float64(v * v)
			frames++
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if frames > 0 {
		power /= float64(frames)
	}
	return
}

func TestSharedDSDLeavesPlaybackOpen(t *testing.T) {
	tone := dsdTone()
	for name, b := range map[string][]byte{"DSF": dsfFile(tone), "DFF": dffFile(tone)} {
		t.Run(name, func(t *testing.T) { checkSharedPlayback(t, b, 1000) })
	}
}

// A separate decoder for loudness (or transcription) must not close the
// playing stream's download or try to close its lightweight view as a root.
func checkSharedPlayback(t *testing.T, b []byte, durationMs int64) {
	t.Helper()
	dl := downloaded(b)
	playing, err := openStream(dl, durationMs)
	if err != nil {
		t.Fatal(err)
	}
	defer playing.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared, err := openSharedContext(ctx, dl, durationMs)
	if err != nil {
		t.Fatal(err)
	}
	if _, sp := shared.source(); sp != nil {
		t.Error("background decoder measured playback spectrum")
	}
	if n, _, _ := decodeTone(t, shared); n == 0 {
		t.Error("background decoder returned no audio")
	}
	shared.Close()
	shared.Close()
	cancel()
	if n, _, _ := decodeTone(t, playing); n == 0 {
		t.Error("playback stopped with the background decoder")
	}
}

// DSD, in a DSF or a DSDIFF, plays as 88.2 kHz PCM: the tone at its pitch
// and about its loudness, a second of it, from the start or from half in.
func TestDSDDecodes(t *testing.T) {
	tone := dsdTone()
	for name, file := range map[string][]byte{"tone.dsf": dsfFile(tone), "tone.dff": dffFile(tone)} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			os.WriteFile(path, file, 0o644)
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			s, err := openStream(opened(f, int64(len(file))), 1000)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if s.SampleRate() != 88200 || s.Len() != 88200 {
				t.Fatalf("rate %d, length %d", s.SampleRate(), s.Len())
			}
			frames, crossings, power := decodeTone(t, s)
			if frames != 88200 {
				t.Errorf("decoded %d frames", frames)
			}
			if hz := float64(crossings) / 2 / (float64(frames) / 88200); math.Abs(hz-1000) > 20 {
				t.Errorf("tone at %.0f Hz", hz)
			}
			if rms := math.Sqrt(power); rms < 0.3 || rms > 0.4 {
				t.Errorf("rms %.3f, want about 0.354", rms)
			}
			if err := s.SetPosition(44100); err != nil {
				t.Fatal(err)
			}
			if rest, _, _ := decodeTone(t, s); rest != 44100 {
				t.Errorf("from half in, %d frames", rest)
			}
		})
	}
}

// Chunk sizes must fit in the enclosing range before conversion or padding.
func TestDSDChunkEnd(t *testing.T) {
	for _, tc := range []struct {
		name         string
		start, limit int64
		size         uint64
		padded       bool
		want         int64
		invalid      bool
	}{
		{name: "exact", start: 12, limit: 16, size: 4, want: 16},
		{name: "padded", start: 12, limit: 16, size: 3, padded: true, want: 16},
		{name: "past parent", start: 12, limit: 16, size: 5, invalid: true},
		{name: "missing padding", start: 12, limit: 15, size: 3, padded: true, invalid: true},
		{name: "wide size", start: 12, limit: math.MaxInt64, size: math.MaxUint64, padded: true, invalid: true},
		{name: "offset at limit", start: math.MaxInt64, limit: math.MaxInt64, size: 1, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			end, err := dsdChunkEnd(tc.start, tc.limit, tc.size, tc.padded)
			if tc.invalid {
				if !errors.Is(err, errDSDChunkRange) {
					t.Fatalf("got %v, want chunk range error", err)
				}
			} else if err != nil || end != tc.want {
				t.Fatalf("got (%d, %v), want (%d, nil)", end, err, tc.want)
			}
		})
	}
}

// The DSD layout must fit its block groups and the supported filter sizes.
func TestDSDPCMFormat(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header dsdHeader
		dsf    bool
		out    int
		step   int
		frames int64
	}{
		{name: "44.1 family", dsf: true, header: dsdHeader{rate: 2822400, channels: 2, length: 8192, block: 4096, samples: 1000}, out: 88200, step: 4, frames: 31},
		{name: "48 family at rate ceiling", header: dsdHeader{rate: maxDSDRate, channels: 1, length: 64}, out: 96000, step: 64, frames: 1},
		{name: "large DFF length", header: dsdHeader{rate: 2822400, channels: 1, length: math.MaxInt64 - 32}, out: 88200, step: 4, frames: (math.MaxInt64 - 32) / 4},
		{name: "unaligned rate", header: dsdHeader{rate: 3072001, channels: 1, length: 8}},
		{name: "rate over ceiling", header: dsdHeader{rate: maxDSDRate + 768000, channels: 1, length: 8}},
		{name: "zero channels", header: dsdHeader{rate: 2822400, length: 8}},
		{name: "partial DFF frame group", header: dsdHeader{rate: 2822400, channels: 2, length: 9}},
		{name: "zero block", dsf: true, header: dsdHeader{rate: 2822400, channels: 1, length: 4096, samples: 64}},
		{name: "oversize block", dsf: true, header: dsdHeader{rate: 2822400, channels: 1, length: maxDSFBlock + 1, block: maxDSFBlock + 1, samples: 64}},
		{name: "partial DSF block group", dsf: true, header: dsdHeader{rate: 2822400, channels: 2, length: 4096, block: 4096, samples: 64}},
		{name: "samples exceed capacity", dsf: true, header: dsdHeader{rate: 2822400, channels: 1, length: 4096, block: 4096, samples: 32769}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, step, frames, err := tc.header.pcmFormat(tc.dsf)
			if tc.out == 0 {
				if err == nil {
					t.Fatal("expected invalid playback layout")
				}
			} else if err != nil || out != tc.out || step != tc.step || frames != tc.frames {
				t.Fatalf("got (%d, %d, %d, %v), want (%d, %d, %d, nil)", out, step, frames, err, tc.out, tc.step, tc.frames)
			}
		})
	}
}

// Small DSF and DSDIFF files decode identically and report a short file as an error.
func TestDSDSmallFiles(t *testing.T) {
	const samples = 2048
	ch := [][]bool{make([]bool, samples), make([]bool, samples)}
	for i := range ch[0] {
		ch[0][i], ch[1][i] = i%3 != 0, i%5 == 0
	}
	dsf := dsfFile(ch)
	f, err := openDSDStream(downloaded(dsf))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dff := dffFile(ch)
	d, err := openDSDStream(downloaded(dff))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	left, right := make([]float32, 2*samples/32), make([]float32, 2*samples/32)
	for _, pair := range []struct {
		s   *dsdStream
		buf []float32
	}{{f, left}, {d, right}} {
		if n, err := pair.s.Read(pair.buf); n != len(pair.buf) || err != nil {
			t.Fatalf("read (%d, %v), want (%d, nil)", n, err, len(pair.buf))
		}
		if n, err := pair.s.Read(pair.buf); n != 0 || err != io.EOF {
			t.Fatalf("read at end (%d, %v), want EOF", n, err)
		}
	}
	// Compare after the 32-frame filter window has filled with file samples.
	for i := 2 * 31; i < len(left); i++ {
		if left[i] != right[i] {
			t.Fatalf("sample %d differs between DSF and DSDIFF", i)
		}
	}
	for name, data := range map[string][]byte{"DSF": dsf, "DSDIFF": dff} {
		short := downloaded(data[:len(data)-1])
		defer short.Close()
		if _, err := openDSDStream(short); !errors.Is(err, errDSDChunkRange) {
			t.Errorf("opening truncated %s returned %v", name, err)
		}
	}
}

// The decoder reports input errors instead of returning a normal end of stream.
func TestDSDReadError(t *testing.T) {
	ch := [][]bool{make([]bool, 320), make([]bool, 320)}
	fault := errors.New("test read error")
	for name, data := range map[string][]byte{"DSF": dsfFile(ch), "DSDIFF": dffFile(ch)} {
		t.Run(name, func(t *testing.T) {
			s, err := openDSDStream(downloaded(data))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.r = bufio.NewReader(bytes.NewReader(nil))
			if n, err := s.Read(make([]float32, 2)); n != 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("read (%d, %v), want unexpected EOF", n, err)
			}
			if err := s.SetPosition(0); err != nil {
				t.Fatal(err)
			}
			s.r = bufio.NewReader(iotest.ErrReader(fault))
			if n, err := s.Read(make([]float32, 2)); n != 0 || !errors.Is(err, fault) {
				t.Fatalf("read (%d, %v), want input error", n, err)
			}
		})
	}
}
