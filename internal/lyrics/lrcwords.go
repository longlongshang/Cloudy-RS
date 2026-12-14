package lyrics

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Word-timed lyrics in a file of the listener's: enhanced LRC, as karaoke
// apps write it, each word after the time it is sung,
//
//	[00:12.00]<00:12.00>Why <00:12.40>do <00:12.80>the <00:13.10>stars<00:14.00>
//
// a time with nothing after it ending the word before; or NetEase's own
// word-timed lyrics (parseYRC), as saved from it. Lines with no word times
// read as LRC's do.

var lrcWordTime = regexp.MustCompile(`<(\d+):(\d+)(?:[.:](\d+))?>`)

// hasYRC reports whether text holds NetEase's word-timed lyrics.
func hasYRC(text string) bool {
	for _, raw := range strings.Split(text, "\n") {
		if yrcLine.MatchString(strings.TrimSpace(raw)) && yrcWord.MatchString(raw) {
			return true
		}
	}
	return false
}

// parseWordLRC reads enhanced LRC: lines whose words carry times of their
// own are word-timed; the others share their time evenly, as LRC's do.
func parseWordLRC(text string) []Line {
	var out []Line
	for _, raw := range strings.Split(text, "\n") {
		times := lrcTime.FindAllStringSubmatchIndex(raw, -1)
		if len(times) == 0 {
			continue
		}
		body := raw[times[len(times)-1][1]:]
		for _, m := range times {
			at := clockAt(raw, m)
			l := Line{At: at}
			marks := lrcWordTime.FindAllStringSubmatchIndex(body, -1)
			if len(marks) == 0 {
				l.Text = strings.TrimSpace(body)
				out = append(out, l)
				continue
			}
			// Text before the first time is sung from the line's start.
			if lead := body[:marks[0][0]]; strings.TrimSpace(lead) != "" {
				l.Words = append(l.Words, Word{Text: lead, Start: at})
			}
			for k, mk := range marks {
				start := clockAt(body, mk)
				if n := len(l.Words); n > 0 && l.Words[n-1].End == 0 {
					l.Words[n-1].End = start
				}
				end := len(body)
				if k+1 < len(marks) {
					end = marks[k+1][0]
				}
				if word := body[mk[1]:end]; word != "" {
					l.Words = append(l.Words, Word{Text: word, Start: start})
				}
			}
			// Spaces between words go with the word before, as parseYRC
			// has them.
			var words []Word
			for _, w := range l.Words {
				if strings.TrimSpace(w.Text) == "" {
					if n := len(words); n > 0 {
						words[n-1].Text += " "
					}
					continue
				}
				words = append(words, w)
			}
			l.Words = words
			for _, w := range l.Words {
				l.Text += w.Text
			}
			l.Text = strings.TrimSpace(l.Text)
			if len(l.Words) > 0 {
				l.Timed = true
				l.At = min(l.At, l.Words[0].Start)
			}
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	var lines []Line
	for _, l := range out {
		if l.Text != "" {
			lines = append(lines, l)
		}
	}
	for i := range lines {
		end := lines[i].At + 6*time.Second
		if i+1 < len(lines) {
			end = min(end, lines[i+1].At)
		}
		l := &lines[i]
		if !l.Timed {
			l.End = end
			l.Words = SpreadWords(l.Text, l.At, end)
			continue
		}
		// The last word, with no time after it, ends with the line.
		if n := len(l.Words); l.Words[n-1].End == 0 {
			l.Words[n-1].End = max(end, l.Words[n-1].Start)
		}
		l.End = l.Words[len(l.Words)-1].End
	}
	return lines
}

// clockAt returns the time of match m of lrcTime or lrcWordTime in s.
func clockAt(s string, m []int) time.Duration {
	min, _ := strconv.Atoi(s[m[2]:m[3]])
	sec, _ := strconv.Atoi(s[m[4]:m[5]])
	var frac time.Duration
	if m[6] >= 0 {
		f := s[m[6]:m[7]]
		n, _ := strconv.Atoi(f)
		frac = time.Duration(n) * time.Second
		for range len(f) {
			frac /= 10
		}
	}
	return time.Duration(min)*time.Minute + time.Duration(sec)*time.Second + frac
}
