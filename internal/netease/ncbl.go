package netease

import (
	"crypto/rand"
	"encoding/binary"
	"math/big"
	"math/bits"
)

// NCBL is the encrypted log file NetEase's own desktop and phone clients
// upload their play logs in, to /api/clientlog/encrypt/upload. The layout
// follows the NeteaseCloudMusicApiEnhanced project's util/ncbl.js (taken
// from folltoshe/netease-report-listen-song), with its compression made a
// real Zstandard frame: a gzip body is accepted and never counted, found by
// the Heartbeat client (docs/archive/netease-playback-history-diagnosis.md).
//
//	"NCBL" | version u32 | header length u16 | uuid [16] | wrapped key [32]
//	| first frame u32 | last frame u32 | frames' length u32       (70 bytes)
//	| 0x4343 u16 | meta length u16 | meta, ChaCha20 under the wrapped key
//	| frames: length u16 | sequence u32 | body, ChaCha20 under the key
//
// All numbers are little-endian. The body is Zstandard, cut into frames of
// at most ncblMaxFrame bytes. The key is random, sent wrapped with a 256-bit
// RSA key of NetEase's; both ciphers take the uuid's first 12 bytes as the
// nonce and its last four, shifted right by two, as the counter.

const (
	ncblVersion   = 3
	ncblFixed     = 70
	ncblMetaBlock = 0x4343
	ncblMaxFrame  = 0x8000
)

// ncblRSA is NetEase's log key: n, with e 65537.
var ncblRSA, _ = new(big.Int).SetString("fd90bd466ff9bc8a3fec2fbcf263b90d5c564879fa5d7aab89b31c1d5cb4139d", 16)

// ncblRandom is what an NCBL file's random parts are; tests fix them.
type ncblRandom struct {
	key  [32]byte
	uuid [16]byte
	seq  uint16
}

func newNCBLRandom() (ncblRandom, error) {
	var r ncblRandom
	var s [2]byte
	for _, b := range [][]byte{r.key[:], r.uuid[:], s[:]} {
		if _, err := rand.Read(b); err != nil {
			return r, err
		}
	}
	r.uuid[6] = r.uuid[6]&0x0f | 0x40
	r.uuid[8] = r.uuid[8]&0x3f | 0x80
	r.seq = binary.LittleEndian.Uint16(s[:])
	return r, nil
}

// ncblEncode makes the NCBL file of meta, the client's cookies as JSON, and
// body, the log records.
func ncblEncode(meta, body []byte, r ncblRandom) []byte {
	key := r.key
	// Below the modulus, so that the wrapped key unwraps to it.
	if key[0] >= 0xa3 {
		key[0] = 0xa2
	}
	wrapped := ncblWrap(key[:])
	var nonce [12]byte
	copy(nonce[:], r.uuid[:12])
	counter := binary.LittleEndian.Uint32(r.uuid[12:]) >> 2

	metaCipher := make([]byte, len(meta))
	chacha20XOR(metaCipher, meta, &wrapped, counter, &nonce)

	packed := zstdRaw(body)
	var frames []byte
	seq := uint32(r.seq)
	for off := 0; off == 0 || off < len(packed); off += ncblMaxFrame {
		slice := packed[off:min(off+ncblMaxFrame, len(packed))]
		cipher := make([]byte, len(slice))
		chacha20XOR(cipher, slice, &key, counter, &nonce)
		frames = binary.LittleEndian.AppendUint16(frames, uint16(len(cipher)))
		frames = binary.LittleEndian.AppendUint32(frames, seq)
		frames = append(frames, cipher...)
		seq++
	}

	out := make([]byte, ncblFixed, ncblFixed+4+len(metaCipher)+len(frames))
	copy(out, "NCBL")
	binary.LittleEndian.PutUint32(out[4:], ncblVersion)
	binary.LittleEndian.PutUint16(out[8:], uint16(ncblFixed+4+len(metaCipher)))
	copy(out[10:], r.uuid[:])
	copy(out[26:], wrapped[:])
	binary.LittleEndian.PutUint32(out[58:], uint32(r.seq))
	binary.LittleEndian.PutUint32(out[62:], seq-1)
	binary.LittleEndian.PutUint32(out[66:], uint32(len(frames)))
	out = binary.LittleEndian.AppendUint16(out, ncblMetaBlock)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(metaCipher)))
	out = append(out, metaCipher...)
	return append(out, frames...)
}

// ncblWrap is key^65537 mod n, big-endian, 32 bytes.
func ncblWrap(key []byte) [32]byte {
	c := new(big.Int).Exp(new(big.Int).SetBytes(key), big.NewInt(65537), ncblRSA)
	var out [32]byte
	c.FillBytes(out[:])
	return out
}

// zstdRaw is a Zstandard frame holding b uncompressed, in raw blocks: as
// valid as a compressed one, and the logs are small. Single segment, its
// size given, no checksum (RFC 8878).
func zstdRaw(b []byte) []byte {
	out := []byte{0x28, 0xb5, 0x2f, 0xfd}
	n := uint64(len(b))
	switch {
	case n < 256:
		out = append(out, 0x20, byte(n))
	case n < 65536+256:
		out = append(out, 0x60)
		out = binary.LittleEndian.AppendUint16(out, uint16(n-256))
	case n < 1<<32:
		out = append(out, 0xa0)
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	default:
		out = append(out, 0xe0)
		out = binary.LittleEndian.AppendUint64(out, n)
	}
	const maxBlock = 128 << 10
	for off := 0; off == 0 || off < len(b); off += maxBlock {
		end := min(off+maxBlock, len(b))
		h := uint32(end-off) << 3 // raw block
		if end == len(b) {
			h |= 1 // the last
		}
		out = append(out, byte(h), byte(h>>8), byte(h>>16))
		out = append(out, b[off:end]...)
	}
	return out
}

// chacha20XOR is RFC 8439's ChaCha20: dst is src XOR the key stream from
// block counter on.
func chacha20XOR(dst, src []byte, key *[32]byte, counter uint32, nonce *[12]byte) {
	var state, work [16]uint32
	state[0], state[1], state[2], state[3] = 0x61707865, 0x3320646e, 0x79622d32, 0x6b206574
	for i := range 8 {
		state[4+i] = binary.LittleEndian.Uint32(key[i*4:])
	}
	for i := range 3 {
		state[13+i] = binary.LittleEndian.Uint32(nonce[i*4:])
	}
	var stream [64]byte
	for off := 0; off < len(src); off += 64 {
		state[12] = counter
		counter++
		work = state
		for range 10 {
			quarter(&work, 0, 4, 8, 12)
			quarter(&work, 1, 5, 9, 13)
			quarter(&work, 2, 6, 10, 14)
			quarter(&work, 3, 7, 11, 15)
			quarter(&work, 0, 5, 10, 15)
			quarter(&work, 1, 6, 11, 12)
			quarter(&work, 2, 7, 8, 13)
			quarter(&work, 3, 4, 9, 14)
		}
		for i := range 16 {
			binary.LittleEndian.PutUint32(stream[i*4:], work[i]+state[i])
		}
		for i := off; i < min(off+64, len(src)); i++ {
			dst[i] = src[i] ^ stream[i-off]
		}
	}
}

func quarter(s *[16]uint32, a, b, c, d int) {
	s[a] += s[b]
	s[d] = bits.RotateLeft32(s[d]^s[a], 16)
	s[c] += s[d]
	s[b] = bits.RotateLeft32(s[b]^s[c], 12)
	s[a] += s[b]
	s[d] = bits.RotateLeft32(s[d]^s[a], 8)
	s[c] += s[d]
	s[b] = bits.RotateLeft32(s[b]^s[c], 7)
}
