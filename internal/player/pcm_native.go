package player

import (
	"math"

	"netease-music-mygo/internal/rustcore"
)

// Only take the contiguous prefix available now. A long metadata chunk or
// slow download falls back to the original chunk reader, which can jump.
func nativePCMHeader(dl *download, off int64, aiff bool) (wavFormat, bool) {
	if !rustcore.Active() || off < 0 || dl.errContext() != nil {
		return wavFormat{}, false
	}
	d := dl.root()
	d.mu.Lock()
	n, size := min(d.avail(off), 4096), d.size
	d.mu.Unlock()
	if n < 12 {
		return wavFormat{}, false
	}
	buf := dl.peek(off, int(n))
	if len(buf) < 12 || (string(buf[:4]) == "FORM") != aiff {
		return wavFormat{}, false
	}
	f, ok := rustcore.ParsePCM(buf, uint64(max(0, size-off)))
	if !ok || f.Start > uint64(math.MaxInt64-off) || f.Length > uint64(math.MaxInt64-off)-f.Start ||
		!pcmShapeOK(int(f.Channels), int(f.Rate)) {
		return wavFormat{}, false
	}
	return wavFormat{
		channels: int(f.Channels), rate: int(f.Rate), bits: int(f.Bits), valid: int(f.Valid),
		align: int(f.Channels * f.Bits / 8), start: off + int64(f.Start), length: int64(f.Length),
		float: f.Flags&rustcore.Floating != 0, bigEndian: f.Flags&rustcore.BigEndian != 0, signed8: f.Flags&rustcore.Signed8 != 0,
	}, true
}

func (f wavFormat) nativeFormat() rustcore.PCM {
	p := rustcore.PCM{Channels: uint32(f.channels), Rate: uint32(f.rate), Bits: uint32(f.bits), Valid: uint32(f.valid)}
	if f.bigEndian {
		p.Flags |= rustcore.BigEndian
	}
	if f.float {
		p.Flags |= rustcore.Floating
	}
	if f.signed8 {
		p.Flags |= rustcore.Signed8
	}
	return p
}
