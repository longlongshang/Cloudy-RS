package rustcore

// PCM is the C layout of audio::pcm::Format. All offsets are relative to
// the container header, not the start of an optional ID3 tag.
type PCM struct {
	Start, Length                      uint64
	Rate, Channels, Bits, Valid, Flags uint32
}

const (
	BigEndian uint32 = 1 << iota
	Floating
	Signed8
)

var (
	header func([]byte, uint64, *PCM) bool
	decode func(*PCM, []byte, []float32) bool
)

func ParsePCM(data []byte, total uint64) (PCM, bool) {
	var result PCM
	if header == nil || len(data) < 12 || !header(data, total, &result) {
		return PCM{}, false
	}
	return result, true
}

func (f *PCM) Decode(src []byte, dst []float32) bool {
	return decode != nil && len(src) > 0 && len(dst) > 0 && decode(f, src, dst)
}
