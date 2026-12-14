package lyrics

import (
	"testing"
	"time"
)

func TestWordLRC(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	lines := FromText("[ti:test]\n[00:12.00]<00:12.00>Why <00:12.40>do <00:12.80>the <00:13.10>stars<00:14.00>\n[00:15.00]第二句没有逐字\n[00:20.00]<00:20.00>爱<00:21.50>你<00:22.00>\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines: %+v", len(lines), lines)
	}
	l := lines[0]
	if !l.Timed || l.Text != "Why do the stars" || len(l.Words) != 4 {
		t.Fatalf("line 1: %+v", l)
	}
	want := []Word{{"Why ", ms(12000), ms(12400)}, {"do ", ms(12400), ms(12800)}, {"the ", ms(12800), ms(13100)}, {"stars", ms(13100), ms(14000)}}
	for i, w := range want {
		if l.Words[i] != w {
			t.Errorf("word %d: %+v, want %+v", i, l.Words[i], w)
		}
	}
	if lines[1].Timed || lines[1].Text != "第二句没有逐字" || len(lines[1].Words) == 0 {
		t.Errorf("line 2, timed by line: %+v", lines[1])
	}
	if w := lines[2].Words; len(w) != 2 || w[0] != (Word{"爱", ms(20000), ms(21500)}) || w[1] != (Word{"你", ms(21500), ms(22000)}) {
		t.Errorf("line 3: %+v", lines[2].Words)
	}
}

// The last word with no time after it ends with the line.
func TestWordLRCLastWordEnds(t *testing.T) {
	lines := FromText("[00:01.00]<00:01.00>one <00:01.50>two\n[00:03.00]<00:03.00>three")
	if got := lines[0].Words[1].End; got != 3*time.Second {
		t.Errorf("two ends at %v, want with the next line at 3s", got)
	}
}

func TestFromTextYRC(t *testing.T) {
	lines := FromText("[1000,2000](1000,500,0)你(1500,1500,0)好\n")
	if len(lines) != 1 || !lines[0].Timed || lines[0].Text != "你好" || len(lines[0].Words) != 2 {
		t.Fatalf("got %+v", lines)
	}
}
