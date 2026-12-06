package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
)

// fileSong is a song of a file of the listener's, as its tags name it.
func fileSong(name, artist, album, albumArtist string) netease.Track {
	return netease.Track{Name: name, LocalPath: `D:\music\` + name + ".flac", Artists: []netease.Artist{{Name: artist}},
		Album: netease.Album{Name: album, TagArtist: albumArtist}}
}

// sortedAlbums groups tracks as 按专辑 does.
func sortedAlbums(tracks []netease.Track) []albumGroup {
	tracks = slices.Clone(tracks)
	joinKnownAlbums(tracks)
	slices.SortStableFunc(tracks, byAlbum)
	return albumGroups(tracks)
}

// The songs of one album with guests are one album: by the album artist
// its files name, or else by the first artist of each, found on NetEase or
// not (#347).
func TestOneAlbumOfFilesWithGuests(t *testing.T) {
	known := fileSong("Headshot", "Lil Tjay", "Destined 2 Win", "")
	known.Artists = []netease.Artist{{ID: 5, Name: "Lil Tjay"}, {ID: 6, Name: "Polo G"}}
	known.Album.ID = 123
	songs := []netease.Track{
		fileSong("Calling My Phone", "Lil Tjay / 6LACK", "Destined 2 Win", "Lil Tjay"),
		fileSong("Born Alone", "Lil Tjay", "Destined 2 Win", ""),
		fileSong("Move On", "Lil Tjay feat. Saweetie", "Destined 2 Win", ""),
		fileSong("Slow Down", "Lil Tjay;Jay Critch", "Destined 2 Win", ""),
		known,
	}
	g := sortedAlbums(songs)
	if len(g) != 1 || g[0].n != len(songs) {
		t.Fatalf("groups %+v, want one of %d", g, len(songs))
	}
	if g[0].artist != "多位歌手" && g[0].artist != "Lil Tjay" {
		t.Errorf("album artist %q", g[0].artist)
	}
}

// Albums of one name by different artists stay apart.
func TestAlbumsOfOneNameStayApart(t *testing.T) {
	songs := []netease.Track{
		fileSong("a", "歌手甲", "精选", ""),
		fileSong("b", "歌手乙", "精选", ""),
		fileSong("c", "歌手甲 / 歌手丙", "精选", ""),
	}
	g := sortedAlbums(songs)
	if len(g) != 2 {
		t.Fatalf("groups %+v, want 歌手甲's and 歌手乙's", g)
	}
	known := fileSong("d", "歌手丁", "精选", "")
	known.Album.ID, known.Artists[0].ID = 9, 4
	if g := sortedAlbums(append(songs, known)); len(g) != 3 {
		t.Errorf("a NetEase album of 歌手丁 took files of others: %+v", g)
	}
}

// NetEase's artists are not taken apart by what their names hold.
func TestAlbumLeadKeepsNetEaseArtists(t *testing.T) {
	tr := netease.Track{Artists: []netease.Artist{{ID: 1, Name: "AC/DC"}}, Album: netease.Album{ID: 2, Name: "Back in Black"}}
	if got := albumLead(&tr); got != "AC/DC" {
		t.Errorf("lead %q", got)
	}
	tr.LocalPath = `D:\music\a.mp3` // downloaded, still NetEase's
	if got := albumLead(&tr); got != "AC/DC" {
		t.Errorf("downloaded, lead %q", got)
	}
}

// A file of the downloads folder whose tags another app changed is read
// again; one unchanged is not, nor are Cloudy's own downloads made anew.
func TestDownloadScanReadsChangedFiles(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "player", "testdata", "seek.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string) (string, time.Time) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return path, info.ModTime()
	}
	changed, _ := write("歌手 - 改过.mp3")
	same, sameAt := write("歌手 - 没改.mp3")
	ours, _ := write("歌手 - 下载的.mp3")
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entry := func(path, name string, at time.Time) download.Item {
		return download.Item{Path: path, ModTime: at, Numbered: true, Keyed: true, Grouped: true, Matched: true,
			Track: netease.Track{ID: 7, Name: name, Duration: 1000, Artists: []netease.Artist{{Name: "旧"}}, Album: netease.Album{Name: "旧专辑"}}}
	}
	mine := entry(ours, "下载的歌", old)
	mine.Level, mine.Matched, mine.Tagged = "exhigh", false, true
	items, err := scanDownloadFolder(dir, []download.Item{entry(changed, "旧名字", old), entry(same, "没改的歌", sameAt), mine}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]download.Item{}
	for _, it := range items {
		by[it.Path] = it
	}
	if it := by[changed]; it.Track.Name == "旧名字" || it.Matched || !it.ModTime.After(old) {
		t.Errorf("changed file kept %+v", it)
	}
	if it := by[same]; it.Track.Name != "没改的歌" {
		t.Errorf("unchanged file read again: %+v", it.Track)
	}
	if it := by[ours]; it.Track.Name != "下载的歌" || it.Track.ID != 7 {
		t.Errorf("Cloudy's own download made anew: %+v", it.Track)
	}
}
