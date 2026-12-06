package player

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
)

// dsdStream decodes DSD, as DSF or DSDIFF (DFF) files hold it, into PCM
// for package audio (a viewer asked, 1.3.2): one bit per sample, at 64 or
// more times CD's rate, low-passed and decimated to 88.2 or 96 kHz. The
// filter is a windowed sinc, summed a byte (eight taps) at a time from
// tables, as DSD players do.
type dsdStream struct {
	dl       *download
	channels int
	outRate  int
	step     int   // bytes of each channel per frame out
	frames   int64 // frames out, in all
	lsbFirst bool  // DSF's bits run from the low one; DSDIFF's from the high
	// Where the sound is: DSF keeps it in blocks of block bytes for each
	// channel in turn, DSDIFF a byte of each channel in turn.
	start, length int64
	block         int
	dsf           bool           // in DSF's blocks
	dsfSkip       int            // bytes of the first block to drop, after a seek
	tables        [][256]float32 // for each byte of the window
	win           [][]byte       // each channel's bytes, the window's first
	r             *bufio.Reader
	at            int64 // the byte of each channel r reads next
	pos           int64 // the frame Read returns next
	pend          []float32
	readErr       error
	spec          *spectrum
	drop          func()
	once          sync.Once
}

// dsdCutoff is where the filter starts cutting, well under the noise DSD
// shapes above the band, which would otherwise alias down into it.
const dsdCutoff = 24000

const (
	maxDSDRate  = 49152000 // DSD1024 in the 48 kHz family
	maxDSFBlock = 64 << 10 // retain support for bounded, nonstandard block sizes
	maxDFFProp  = 1 << 20
)

var errDSDChunkRange = errors.New("dsd: chunk exceeds its container")

// dsdHeader is what a DSD file says of its sound.
type dsdHeader struct {
	rate, channels uint32
	samples        int64 // DSD samples of each channel
	start, length  int64
	block          uint32
	lsbFirst       bool
}

// dsdChunkEnd checks the payload and any alignment byte before adding either.
func dsdChunkEnd(start, limit int64, size uint64, padded bool) (int64, error) {
	if start < 0 || start > limit || size > uint64(limit-start) {
		return 0, errDSDChunkRange
	}
	end := start + int64(size)
	if padded && size&1 != 0 {
		if end == limit {
			return 0, errDSDChunkRange
		}
		end++
	}
	return end, nil
}

func dsdFileLimit(dl *download) int64 {
	if size := dl.totalSize(); size > 0 {
		return size
	}
	return math.MaxInt64
}

func readDSDFull(r io.Reader, b []byte) error {
	_, err := io.ReadFull(r, b)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func readDSDAt(dl *download, off int64, b []byte) error {
	return readDSDFull(&downloadReader{d: dl, pos: off}, b)
}

// readDSFHeader reads the "DSD ", "fmt " and "data" chunk headers.
func readDSFHeader(dl *download) (dsdHeader, error) {
	const dsdSize, minFmtSize, dataHeaderSize = 28, 52, 12
	var b [dsdSize + minFmtSize]byte
	if err := readDSDAt(dl, 0, b[:]); err != nil {
		return dsdHeader{}, err
	}
	le := binary.LittleEndian
	if string(b[:4]) != "DSD " || le.Uint64(b[4:12]) != dsdSize || string(b[28:32]) != "fmt " {
		return dsdHeader{}, errors.New("dsd: not a DSF file")
	}
	limit, err := dsdChunkEnd(0, dsdFileLimit(dl), le.Uint64(b[12:20]), false)
	if err != nil {
		return dsdHeader{}, err
	}
	if metadata := le.Uint64(b[20:28]); metadata != 0 {
		limit, err = dsdChunkEnd(0, limit, metadata, false)
		if err != nil {
			return dsdHeader{}, err
		}
	}
	fmtSize := le.Uint64(b[32:40])
	if fmtSize < minFmtSize {
		return dsdHeader{}, errors.New("dsd: short DSF format chunk")
	}
	data, err := dsdChunkEnd(dsdSize, limit, fmtSize, false)
	if err != nil {
		return dsdHeader{}, err
	}
	start, err := dsdChunkEnd(data, limit, dataHeaderSize, false)
	if err != nil {
		return dsdHeader{}, err
	}
	samples, bitOrder := le.Uint64(b[64:72]), le.Uint32(b[60:64])
	if samples > math.MaxInt64 || (bitOrder != 1 && bitOrder != 8) {
		return dsdHeader{}, errors.New("dsd: invalid DSF sample format")
	}
	h := dsdHeader{
		channels: le.Uint32(b[52:56]),
		rate:     le.Uint32(b[56:60]),
		samples:  int64(samples),
		block:    le.Uint32(b[72:76]),
		lsbFirst: bitOrder == 1,
	}
	if le.Uint32(b[44:48]) != 0 {
		return dsdHeader{}, errors.New("dsd: not raw DSD")
	}
	var d [dataHeaderSize]byte
	if err := readDSDAt(dl, data, d[:]); err != nil {
		return dsdHeader{}, err
	}
	dataSize := le.Uint64(d[4:12])
	if string(d[:4]) != "data" || dataSize < dataHeaderSize {
		return dsdHeader{}, errors.New("dsd: invalid DSF data chunk")
	}
	end, err := dsdChunkEnd(data, limit, dataSize, false)
	if err != nil {
		return dsdHeader{}, err
	}
	h.start, h.length = start, end-start
	return h, nil
}

// readDFFHeader reads a DSDIFF's chunks: its properties, then its sound.
func readDFFHeader(dl *download) (dsdHeader, error) {
	be := binary.BigEndian
	var b [16]byte
	if err := readDSDAt(dl, 0, b[:]); err != nil {
		return dsdHeader{}, err
	}
	if string(b[:4]) != "FRM8" || string(b[12:16]) != "DSD " {
		return dsdHeader{}, errors.New("dsd: not a DSDIFF file")
	}
	limit, err := dsdChunkEnd(12, dsdFileLimit(dl), be.Uint64(b[4:12]), false)
	if err != nil {
		return dsdHeader{}, err
	}
	h := dsdHeader{channels: 2}
	var c [12]byte
	for off := int64(16); limit-off >= 12; {
		if err := readDSDAt(dl, off, c[:]); err != nil {
			return dsdHeader{}, err
		}
		n := be.Uint64(c[4:12])
		body := off + 12
		next, err := dsdChunkEnd(body, limit, n, true)
		if err != nil {
			return dsdHeader{}, err
		}
		switch string(c[:4]) {
		case "PROP":
			if n < 4 || n > maxDFFProp {
				return dsdHeader{}, errors.New("dsd: invalid DSDIFF property size")
			}
			p := make([]byte, int(n))
			if err := readDSDAt(dl, body, p); err != nil {
				return dsdHeader{}, err
			}
			if err := readDFFProperties(&h, p); err != nil {
				return dsdHeader{}, err
			}
		case "DSD ":
			h.start, h.length = body, int64(n)
			return h, nil
		case "DST ":
			return dsdHeader{}, errors.New("dsd: compressed (DST) DSDIFF")
		}
		off = next
	}
	return dsdHeader{}, errors.New("dsd: no DSDIFF sound data")
}

func readDFFProperties(h *dsdHeader, p []byte) error {
	if len(p) < 4 || string(p[:4]) != "SND " {
		return errors.New("dsd: invalid DSDIFF property type")
	}
	be := binary.BigEndian
	for off, limit := int64(4), int64(len(p)); off < limit; {
		if limit-off < 12 {
			return errDSDChunkRange
		}
		body := off + 12
		n := be.Uint64(p[off+4 : body])
		next, err := dsdChunkEnd(body, limit, n, true)
		if err != nil {
			return err
		}
		v := p[body : body+int64(n)]
		switch string(p[off : off+4]) {
		case "FS  ":
			if len(v) < 4 {
				return errors.New("dsd: short DSDIFF sample rate")
			}
			h.rate = be.Uint32(v)
		case "CHNL":
			if len(v) < 2 {
				return errors.New("dsd: short DSDIFF channel count")
			}
			h.channels = uint32(be.Uint16(v))
			if len(v) < 2+4*int(h.channels) {
				return errors.New("dsd: short DSDIFF channel list")
			}
		case "CMPR":
			if len(v) < 4 {
				return errors.New("dsd: short DSDIFF compression type")
			}
			if string(v[:4]) != "DSD " {
				return errors.New("dsd: compressed (DST) DSDIFF")
			}
		}
		off = next
	}
	return nil
}

// pcmFormat validates the decoded layout before sizing the filter or sound buffers.
func (h dsdHeader) pcmFormat(dsf bool) (out, step int, frames int64, err error) {
	if h.channels == 0 || h.channels > 8 || h.length <= 0 {
		return 0, 0, 0, errors.New("dsd: unexpected format")
	}
	if h.rate < 2822400/2 || h.rate > maxDSDRate {
		return 0, 0, 0, errors.New("dsd: unexpected rate")
	}
	// 88.2 kHz from the 44.1 family, 96 from the 48.
	out = 88200
	if h.rate%88200 != 0 {
		out = 96000
	}
	if h.rate%uint32(8*out) != 0 {
		return 0, 0, 0, errors.New("dsd: unexpected rate")
	}
	step = int(h.rate) / (8 * out)
	group := int64(h.channels)
	if dsf {
		if h.block == 0 || h.block > maxDSFBlock {
			return 0, 0, 0, errors.New("dsd: invalid DSF block size")
		}
		group *= int64(h.block)
	}
	if h.length%group != 0 {
		return 0, 0, 0, errors.New("dsd: incomplete sound data group")
	}
	bytesPerChannel := h.length / int64(h.channels)
	if !dsf {
		return out, step, bytesPerChannel / int64(step), nil
	}
	if h.samples <= 0 || (h.samples-1)/8 >= bytesPerChannel {
		return 0, 0, 0, errors.New("dsd: invalid DSF sample count")
	}
	return out, step, h.samples / int64(8*step), nil
}

func openDSDStream(dl *download) (*dsdStream, error) {
	var magic [4]byte
	if err := readDSDAt(dl, 0, magic[:]); err != nil {
		return nil, err
	}
	dsf := string(magic[:]) != "FRM8"
	var h dsdHeader
	var err error
	if dsf {
		h, err = readDSFHeader(dl)
	} else {
		h, err = readDFFHeader(dl)
	}
	if err != nil {
		return nil, err
	}
	out, step, frames, err := h.pcmFormat(dsf)
	if err != nil {
		return nil, err
	}
	s := &dsdStream{
		dl: dl, channels: int(h.channels), outRate: out, step: step,
		frames: frames, lsbFirst: h.lsbFirst,
		start: h.start, length: h.length, block: int(h.block), dsf: dsf, drop: dl.Close,
	}
	s.tables = dsdTables(int(h.rate), 32*s.step, h.lsbFirst)
	s.spec = dl.spectrum(out, s.frames)
	s.seekBytes(0)
	return s, nil
}

// dsdTables are the filter's taps, eight to a byte, summed for each value
// the byte can have: n bytes of them.
func dsdTables(rate, n int, lsbFirst bool) [][256]float32 {
	taps := make([]float64, n*8)
	fc := float64(dsdCutoff) / float64(rate)
	sum := 0.0
	for i := range taps {
		x := float64(i) - float64(len(taps)-1)/2
		v := 2 * fc
		if x != 0 {
			v = math.Sin(2*math.Pi*fc*x) / (math.Pi * x)
		}
		// Blackman.
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(len(taps)-1)) + 0.08*math.Cos(4*math.Pi*float64(i)/float64(len(taps)-1))
		taps[i] = v * w
		sum += taps[i]
	}
	tables := make([][256]float32, n)
	for j := range tables {
		for b := 0; b < 256; b++ {
			v := 0.0
			for k := 0; k < 8; k++ {
				bit := b >> (7 - k) & 1
				if lsbFirst {
					bit = b >> k & 1
				}
				if bit == 1 {
					v += taps[j*8+k] / sum
				} else {
					v -= taps[j*8+k] / sum
				}
			}
			tables[j][b] = float32(v)
		}
	}
	return tables
}

func (s *dsdStream) SampleRate() int { return s.outRate }
func (s *dsdStream) Channels() int   { return 2 }
func (s *dsdStream) Len() int64      { return s.frames }

// format is the rate of a channel's bits, 2.8224 MHz for DSD64, and one
// bit a sample.
func (s *dsdStream) format() (rate, bits int) { return s.outRate * s.step * 8, 1 }

// seekBytes reads on from byte at of each channel, the window filled with
// silence before it: DSD's silence is ones and zeros by turns.
func (s *dsdStream) seekBytes(at int64) {
	n := len(s.tables)
	s.win = make([][]byte, s.channels)
	for c := range s.win {
		w := make([]byte, n-s.step, n*4)
		for i := range w {
			w[i] = 0x69 // 01101001: as many ones as zeros
		}
		s.win[c] = w
	}
	s.at = at
	off := s.start + at*int64(s.channels)
	if s.dsf {
		group := at / int64(s.block)
		off = s.start + group*int64(s.block)*int64(s.channels)
	}
	s.r = bufio.NewReaderSize(io.LimitReader(&downloadReader{d: s.dl, pos: off}, s.start+s.length-off), 64<<10)
	s.readErr = nil
	s.dsfSkip = 0
	if s.dsf {
		s.dsfSkip = int(at % int64(s.block))
	}
}

// fill reads more of each channel into its window: a block group of DSF,
// or a stretch of DSDIFF.
func (s *dsdStream) fill() error {
	total := s.length / int64(s.channels)
	if s.at >= total {
		return io.ErrUnexpectedEOF
	}
	if s.dsf {
		group := make([]byte, s.block*s.channels)
		if err := readDSDFull(s.r, group); err != nil {
			return err
		}
		from := s.dsfSkip
		s.dsfSkip = 0
		for c := range s.win {
			s.win[c] = append(s.win[c], group[c*s.block+from:(c+1)*s.block]...)
		}
		s.at += int64(s.block - from)
		return nil
	}
	n := int(min(4096, total-s.at)) * s.channels
	chunk := make([]byte, n)
	if err := readDSDFull(s.r, chunk); err != nil {
		return err
	}
	for i := 0; i < n; i += s.channels {
		for c := range s.win {
			s.win[c] = append(s.win[c], chunk[i+c])
		}
	}
	s.at += int64(n / s.channels)
	return nil
}

func (s *dsdStream) Read(dst []float32) (int, error) {
	if s.readErr != nil {
		return 0, s.readErr
	}
	if s.pos >= s.frames {
		return 0, io.EOF
	}
	n := len(s.tables)
	want := min(int64(len(dst)/2), s.frames-s.pos)
	out := dst[:0]
	for int64(len(out)/2) < want {
		if len(s.win[0]) < n {
			if err := s.fill(); err != nil {
				s.readErr = err
				break
			}
			continue
		}
		var l, r float32
		for c := 0; c < min(s.channels, 2); c++ {
			w := s.win[c][:n]
			v := float32(0)
			for j, b := range w {
				v += s.tables[j][b]
			}
			if c == 0 {
				l = v
			} else {
				r = v
			}
		}
		if s.channels == 1 {
			r = l
		}
		out = append(out, l, r)
		for c := range s.win {
			s.win[c] = s.win[c][s.step:]
		}
	}
	// Keep the windows from growing past what is read next.
	for c := range s.win {
		if cap(s.win[c]) > 8*n && len(s.win[c]) < 2*n {
			s.win[c] = append(make([]byte, 0, 4*n), s.win[c]...)
		}
	}
	if len(out) != 0 {
		s.spec.feed(s.pos, out)
		s.pos += int64(len(out) / 2)
	}
	return len(out), s.readErr
}

// SetPosition goes to frame, reading on from the bytes it is made of.
func (s *dsdStream) SetPosition(frame int64) error {
	frame = max(0, min(frame, s.frames))
	s.seekBytes(frame * int64(s.step))
	s.pos = frame
	return nil
}

func (s *dsdStream) source() (*download, *spectrum) { return s.dl, s.spec }

func (s *dsdStream) Close() error {
	s.once.Do(s.drop)
	return nil
}
