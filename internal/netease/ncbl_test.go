package netease

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// RFC 8439 2.4.2: the sunscreen text under its key, nonce and counter 1.
func TestChaCha20RFC8439(t *testing.T) {
	var key [32]byte
	for i := range key {
		key[i] = byte(i)
	}
	nonce := [12]byte{0, 0, 0, 0, 0, 0, 0, 0x4a, 0, 0, 0, 0}
	plain := []byte("Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.")
	want, _ := hex.DecodeString("6e2e359a2568f98041ba0728dd0d6981e97e7aec1d4360c20a27afccfd9fae0bf91b65c5524733ab8f593dabcd62b3571639d624e65152ab8f530c359f0861d807ca0dbf500d6a6156a38e088a22b65e52bc514d16ccf806818ce91ab77937365af90bbf74a35be6b40b8eedf2785e42874d")
	got := make([]byte, len(plain))
	chacha20XOR(got, plain, &key, 1, &nonce)
	if !bytes.Equal(got, want) {
		t.Fatalf("got %x", got)
	}
}

// ncblSample is a file api-enhanced's util/ncbl.js made with fixed random
// parts (testdata/ncbl-node.cjs).
type ncblSample struct {
	Name, Key, UUID, Meta, BodySha, File string
	Seq                                  uint16
	BodyLen                              int
}

func ncblSampleBody(name string) []byte {
	switch name {
	case "a":
		return []byte("x")
	case "b":
		return []byte("1765112345\x01_pld\x01{\"id\":\"1\",\"time\":42}\n")
	}
	return bytes.Repeat([]byte("y"), 70000)
}

// ncblFrames returns an NCBL file's header with its meta, and its frames'
// bodies decrypted under key, joined.
func ncblFrames(t *testing.T, file, key []byte) (head, body []byte) {
	t.Helper()
	n := int(binary.LittleEndian.Uint16(file[8:]))
	var k [32]byte
	copy(k[:], key)
	var nonce [12]byte
	copy(nonce[:], file[10:22])
	counter := binary.LittleEndian.Uint32(file[22:]) >> 2
	if int(binary.LittleEndian.Uint32(file[66:])) != len(file)-n {
		t.Fatalf("frames' length %d, file has %d", binary.LittleEndian.Uint32(file[66:]), len(file)-n)
	}
	seq := binary.LittleEndian.Uint32(file[58:])
	for off := n; off < len(file); {
		size := int(binary.LittleEndian.Uint16(file[off:]))
		if got := binary.LittleEndian.Uint32(file[off+2:]); got != seq {
			t.Fatalf("frame %d, want %d", got, seq)
		}
		plain := make([]byte, size)
		chacha20XOR(plain, file[off+6:off+6+size], &k, counter, &nonce)
		body = append(body, plain...)
		off += 6 + size
		seq++
	}
	if last := binary.LittleEndian.Uint32(file[62:]); last != seq-1 {
		t.Fatalf("last frame %d, frames end at %d", last, seq-1)
	}
	return file[:n], body
}

// The file is the one api-enhanced makes, its header, wrapped key and
// encrypted meta byte for byte; only the body differs, Zstandard in raw
// blocks where Node compressed it, and holds the same records.
func TestNCBLMatchesNode(t *testing.T) {
	raw, err := os.ReadFile("testdata/ncbl-node.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []ncblSample
	if err := json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	for _, s := range samples {
		t.Run(s.Name, func(t *testing.T) {
			body := ncblSampleBody(s.Name)
			if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != s.BodySha {
				t.Fatal("sample body differs")
			}
			var r ncblRandom
			key, _ := hex.DecodeString(s.Key)
			uuid, _ := hex.DecodeString(s.UUID)
			copy(r.key[:], key)
			copy(r.uuid[:], uuid)
			r.seq = s.Seq
			node, _ := hex.DecodeString(s.File)
			ours := ncblEncode([]byte(s.Meta), body, r)

			// The key as it went: below the modulus.
			if key[0] >= 0xa3 {
				key[0] = 0xa2
			}
			nodeHead, _ := ncblFrames(t, node, key)
			ourHead, packed := ncblFrames(t, ours, key)
			// All but the frames' last number and length, which follow the
			// compressed size.
			if !bytes.Equal(ourHead[:62], nodeHead[:62]) || !bytes.Equal(ourHead[70:], nodeHead[70:]) {
				t.Fatalf("header\n ours %x\n node %x", ourHead, nodeHead)
			}
			if !bytes.Equal(packed, zstdRaw(body)) {
				t.Fatal("body is not the records in a Zstandard frame")
			}
		})
	}
}

func TestZstdRawFrame(t *testing.T) {
	for _, n := range []int{0, 1, 255, 256, 65791, 65792, 131072, 131073, 300000} {
		b := bytes.Repeat([]byte{7}, n)
		f := zstdRaw(b)
		if !bytes.Equal(f[:4], []byte{0x28, 0xb5, 0x2f, 0xfd}) {
			t.Fatal("magic")
		}
		// Header, then a 3-byte header per block of at most 128 KiB.
		fcs := map[byte]int{0x20: 1, 0x60: 2, 0xa0: 4, 0xe0: 8}[f[4]]
		blocks := max(1, (n+(128<<10)-1)/(128<<10))
		if len(f) != 5+fcs+3*blocks+n {
			t.Errorf("%d bytes: frame of %d", n, len(f))
		}
	}
}

// Node's own ChaCha20 and Zstandard open the files made here, multi-frame
// ones too, to the records and meta put in. Skipped without Node 22.15+.
func TestNCBLNodeOpens(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	if out, err := exec.Command(node, "-e", "process.exit(typeof require('zlib').zstdDecompressSync == 'function' ? 0 : 1)").CombinedOutput(); err != nil {
		t.Skipf("node has no zstd: %s", out)
	}
	dir := t.TempDir()
	meta := `{"MUSIC_U":"u","os":"pc"}`
	for _, n := range []int{0, 1, 300, 0x8000, 0x8001, 200000} {
		body := make([]byte, n)
		for i := range body {
			body[i] = byte('a' + i%26)
		}
		r, err := newNCBLRandom()
		if err != nil {
			t.Fatal(err)
		}
		r.key[0] = 0xff
		file := filepath.Join(dir, "f")
		os.WriteFile(file, ncblEncode([]byte(meta), body, r), 0o600)
		key := r.key
		key[0] = 0xa2
		out, err := exec.Command(node, "testdata/ncbl-decode.mjs", file, hex.EncodeToString(key[:])).CombinedOutput()
		if err != nil {
			t.Fatalf("%d bytes: %v %s", n, err, out)
		}
		var got struct{ Meta, Body string }
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("%s", out)
		}
		if got.Meta != meta || got.Body != string(body) {
			t.Fatalf("%d bytes: opened to %q / %d bytes", n, got.Meta, len(got.Body))
		}
	}
}

func TestNCBLRecord(t *testing.T) {
	c := newNCBLContext(map[string]string{"MUSIC_U": "u", "__csrf": "c"}, "DEV")
	if c.version != "3.1.17" || c.versionCode != "204416" {
		t.Fatalf("version %q %q", c.version, c.versionCode)
	}
	m, _ := json.Marshal(c.meta())
	if !strings.HasPrefix(string(m), `{"JSESSIONID-WYYY":"","MUSIC_U":"u",`) || !strings.Contains(string(m), `"deviceId":"DEV"`) || !strings.Contains(string(m), `"os":"pc"`) {
		t.Fatalf("meta %s", m)
	}
	if !strings.Contains(c.meta().cookie(), "__csrf=c; __remember_me=true; _iuqxldmzr_=33") {
		t.Fatalf("cookie %s", c.meta().cookie())
	}
}
