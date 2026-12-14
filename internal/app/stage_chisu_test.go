package app

import (
	"testing"
	"time"

	"netease-music-mygo/internal/lyrics"
)

// chisuLines is a song of mixed lines: Chinese, English with spaces, a
// chorus sung twice, and an empty one.
func chisuLines() []lyrics.Line {
	texts := []string{"一二三四五六", "hello there my friend", "", "副歌这一句", "七八九十", "副歌这一句", "the last line"}
	var lines []lyrics.Line
	for i, s := range texts {
		at := time.Duration(i) * 4 * time.Second
		l := lyrics.Line{At: at, End: at + 3*time.Second, Text: s}
		l.Words = lyrics.SpreadWords(s, l.At, l.End)
		lines = append(lines, l)
	}
	return lines
}

// 尺素 lays out every line that has text, once, in order of singing, each
// character written no earlier than the one before, and lays it out the
// same way again.
func TestChisuLayout(t *testing.T) {
	lines := chisuLines()
	key := chisuKey{n: len(lines), w: 1200, h: 720}
	page := layoutChisu(lines, 1200, 720, key)
	if len(page.blocks) != 6 {
		t.Fatalf("%d blocks, want 6 (the empty line left out)", len(page.blocks))
	}
	for k, b := range page.blocks {
		if k > 0 && b.line <= page.blocks[k-1].line {
			t.Errorf("block %d is line %d, after line %d", k, b.line, page.blocks[k-1].line)
		}
		if len(b.g) == 0 {
			t.Fatalf("line %q has no characters", b.text)
		}
		for i := 1; i < len(b.g); i++ {
			if b.g[i].at < b.g[i-1].at {
				t.Errorf("line %q: character %d written at %v, before %v", b.text, i, b.g[i].at, b.g[i-1].at)
			}
		}
		if b.g[0].at < lines[b.line].At || b.g[len(b.g)-1].at > lines[b.line].End {
			t.Errorf("line %q written from %v to %v, outside its line", b.text, b.g[0].at, b.g[len(b.g)-1].at)
		}
		if b.from >= lines[b.line].At {
			t.Errorf("line %q: the caret comes at %v, not before the line", b.text, b.from)
		}
	}
	again := layoutChisu(lines, 1200, 720, key)
	for k := range page.blocks {
		if a, b := page.blocks[k], again.blocks[k]; a.x != b.x || a.y != b.y || a.size != b.size {
			t.Errorf("line %q laid out at %v,%v size %v, then %v,%v size %v", a.text, a.x, a.y, a.size, b.x, b.y, b.size)
		}
	}
	// The words of the English line keep their spaces: they are written
	// as a word ends, not with the next one.
	en := page.blocks[1]
	if n := en.written(lines[1].Words[0].End - time.Millisecond); n > len("hello") {
		t.Errorf("before its first word ends, %d characters of %q are written", n, en.text)
	}
}

// Shuffled, lines do not all stack in singing order down one column.
func TestChisuShuffled(t *testing.T) {
	lines := chisuLines()
	page := layoutChisu(lines, 1200, 720, chisuKey{w: 1200, h: 720})
	down := true
	for k := 1; k < len(page.blocks); k++ {
		if page.blocks[k].y < page.blocks[k-1].y {
			down = false
		}
	}
	if down {
		t.Error("shuffled, every line is still below the one before")
	}
}

// The caret is steady half a second after a character, then blinks every
// 530 ms; the wait is until it next changes.
func TestChisuCaretBlink(t *testing.T) {
	for _, c := range []struct {
		since time.Duration
		on    bool
		wait  time.Duration
	}{
		{0, true, 500 * time.Millisecond},
		{400 * time.Millisecond, true, 100 * time.Millisecond},
		{600 * time.Millisecond, true, 430 * time.Millisecond},
		{1100 * time.Millisecond, false, 460 * time.Millisecond},
		{1600 * time.Millisecond, true, 490 * time.Millisecond},
	} {
		if on := chisuCaretOn(c.since); on != c.on {
			t.Errorf("%v after: shows %v, want %v", c.since, on, c.on)
		}
		if w := chisuBlinkWait(c.since); w != c.wait {
			t.Errorf("%v after: waits %v, want %v", c.since, w, c.wait)
		}
	}
}

// 尺素 shows the song as it plays and as it is sought, and its menu sets
// how it writes.
func TestChisuStage(t *testing.T) {
	a, tt, _ := playingApp()
	a.nowPlaying, a.npPane = true, paneStage
	a.settings.StageStyle = "chisu"
	for _, at := range []time.Duration{0, 2 * time.Second, 31 * time.Second, 12 * time.Second, 115 * time.Second} {
		a.pl.Seek(at)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	if a.chisu == nil || len(a.chisu.blocks) != 12 {
		t.Fatalf("the page is %v, want the 12 lines", a.chisu)
	}
	if err := tt.Click("律动效果"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if err := chooseItem(tt, "光标", "方块"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Texts())
	}
	if a.settings.Chisu.Caret != "block" {
		t.Errorf("chose 方块: caret %q", a.settings.Chisu.Caret)
	}
}

// A plain LRC's last line, given more time than the song has left, is
// written before the song ends, and the page is looked over before then.
func TestChisuLastLineInSong(t *testing.T) {
	l := lyrics.Line{At: 58 * time.Second, End: 64 * time.Second, Text: "一二三四"}
	l.Words = lyrics.SpreadWords(l.Text, l.At, l.End)
	lines := []lyrics.Line{l}
	page := layoutChisu(lines, 1200, 720, chisuKey{end: 60 * time.Second, w: 1200, h: 720})
	if done := page.blocks[0].done(); done >= 60*time.Second {
		t.Errorf("the last character is written at %v, after the song ends", done)
	}
	if page.overviewAt >= 60*time.Second {
		t.Errorf("the page is looked over at %v, after the song ends", page.overviewAt)
	}
}
