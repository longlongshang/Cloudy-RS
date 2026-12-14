package lyrics

import (
	"strings"
	"time"
)

// SungAt returns how far into words the singing is at pos: word i is
// being sung, f of the way through it, every word before it sung whole and
// none after it begun. Before the first word it returns -1. Between two
// words it holds at the end of the one sung, f 1, rather than creeping
// into the next before it begins. A word running past the start of the
// next, as Kugou's and TTML's lyrics now and then have it, ends there, so
// that the singing only ever moves on.
func SungAt(words []Word, pos time.Duration) (i int, f float64) {
	if len(words) == 0 || pos < words[0].Start {
		return -1, 0
	}
	i = len(words) - 1
	for k := 1; k < len(words); k++ {
		if pos < words[k].Start {
			i = k - 1
			break
		}
	}
	start, end := words[i].Start, SungEnd(words, i)
	if pos >= end || end <= start {
		return i, 1
	}
	return i, float64(pos-start) / float64(end-start)
}

// SungEnd returns when word i of words is sung through: its end, or the
// start of the next word if that comes first.
func SungEnd(words []Word, i int) time.Duration {
	end := words[i].End
	if i+1 < len(words) {
		if next := words[i+1].Start; next < end && next >= words[i].Start {
			end = next
		}
	}
	return end
}

// Inked returns how many bytes of a word's text the singing passes over:
// the text without the spaces after it, which NetEase's word-timed lyrics
// give the word before them (parseYRC). Swept with the word, they took a
// share of its time, and the letters were lit before they were sung.
func Inked(text string) int {
	return len(strings.TrimRight(text, " \t　"))
}
