package local

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// mp3With is an MP3 whose ID3v2.3 tag has frames, in that order.
func mp3With(frames ...[]byte) []byte {
	body := bytes.Join(frames, nil)
	header := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 0}
	size := len(body)
	header[6], header[7], header[8], header[9] = byte(size>>21)&0x7f, byte(size>>14)&0x7f, byte(size>>7)&0x7f, byte(size)&0x7f
	return append(append(header, body...), mp3Frames()...)
}

// The album artist (TPE2) is read on its own, before the song's artist
// or after: it was read as the song's artist when it came first, and the
// songs of one album with guests had artists of their own (#347). With no
// artist of the song, the album's is its.
func TestReadAlbumArtist(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name          string
		frames        [][]byte
		artist, album string
	}{
		{"before.mp3", [][]byte{id3Frame("TPE2", utf16Text("Lil Tjay")), id3Frame("TPE1", utf16Text("Lil Tjay / Polo G"))}, "Lil Tjay / Polo G", "Lil Tjay"},
		{"after.mp3", [][]byte{id3Frame("TPE1", utf16Text("Lil Tjay / Polo G")), id3Frame("TPE2", utf16Text("Lil Tjay"))}, "Lil Tjay / Polo G", "Lil Tjay"},
		{"only.mp3", [][]byte{id3Frame("TIT2", utf16Text("Calling My Phone")), id3Frame("TPE2", utf16Text("Lil Tjay"))}, "Lil Tjay", "Lil Tjay"},
		{"none.mp3", [][]byte{id3Frame("TIT2", utf16Text("F.N")), id3Frame("TPE1", utf16Text("Lil Tjay"))}, "Lil Tjay", ""},
	}
	for _, c := range cases {
		path := filepath.Join(dir, c.name)
		if err := os.WriteFile(path, mp3With(c.frames...), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := Read(path)
		if err != nil {
			t.Fatal(err)
		}
		if s.Artist != c.artist || s.AlbumArtist != c.album {
			t.Errorf("%s: artist %q, album artist %q; want %q, %q", c.name, s.Artist, s.AlbumArtist, c.artist, c.album)
		}
	}
}
