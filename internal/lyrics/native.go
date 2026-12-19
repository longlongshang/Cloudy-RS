package lyrics

import (
	"sort"
	"strings"
	"time"

	"netease-music-mygo/internal/rustcore"
)

// parseNative crosses the ABI once per file. Strings borrow the same input as
// the Go parser. No foreign allocation is held by a line or the renderer.
func parseNative(text string, timed bool) ([]Line, bool) {
	if text == "" {
		return nil, true
	}
	if !rustcore.Active() || len(text) > 16<<20 {
		return nil, false
	}
	format, capacity := rustcore.LRC, strings.Count(text, "[")
	if timed {
		format = rustcore.YRC
		capacity += strings.Count(text, "(")
	}
	// Every record needs at least five input bytes, even for [0:0].
	capacity = min(capacity, len(text)/5)
	if capacity == 0 {
		return nil, true
	}
	marks := make([]rustcore.Mark, capacity)
	n := rustcore.Parse(format, text, marks)
	if n < 0 || n > len(marks) {
		return nil, false
	}
	marks = marks[:n]
	var lines []Line
	if n > 0 {
		lines = make([]Line, 0, min(n, strings.Count(text, "\n")+1))
	}
	span := func(m rustcore.Mark) (string, bool) {
		lo, hi := int(m.Offset), int(m.Offset)+int(m.Length)
		if lo < 0 || hi < lo || hi > len(text) {
			return "", false
		}
		return text[lo:hi], true
	}
	for len(marks) > 0 {
		m := marks[0]
		marks = marks[1:]
		line := Line{At: time.Duration(m.Start), End: time.Duration(m.End), Timed: timed}
		if timed {
			if m.Words == 0 || uint64(m.Words) > uint64(len(marks)) {
				return nil, false
			}
			line.Words = make([]Word, m.Words)
			var body strings.Builder
			for i, w := range marks[:m.Words] {
				word, ok := span(w)
				if !ok || uint64(w.Spaces) > uint64(len(text)) {
					return nil, false
				}
				if w.Spaces > 0 {
					word += strings.Repeat(" ", int(w.Spaces))
				}
				line.Words[i] = Word{Text: word, Start: time.Duration(w.Start), End: time.Duration(w.End)}
				body.WriteString(word)
			}
			line.Text = strings.TrimSpace(body.String())
			marks = marks[m.Words:]
		} else {
			var ok bool
			line.Text, ok = span(m)
			if !ok {
				return nil, false
			}
		}
		lines = append(lines, line)
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At < lines[j].At })
	return lines, true
}
