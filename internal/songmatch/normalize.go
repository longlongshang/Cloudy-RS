package songmatch

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type version uint8

const (
	live version = 1 << iota
	backing
	piano
	remix
	dj
	cover
	instrumental
)

var (
	artistSeparator  = regexp.MustCompile(`(?i)[/,、&]|\bfeat\.`)
	annotationTail   = regexp.MustCompile(`(?i)\s+[-–—]\s+(?:from|feat\.?)\s+.+$`)
	versionTail      = regexp.MustCompile(`(?i)[\s\-–—]+(?:live(?:\s+version)?|instrumental|piano(?:\s+version)?|remix|dj|cover|accompaniment|现场|現場|钢琴|鋼琴|翻自|翻唱|伴奏|纯音乐|純音樂)(?:版|版本)?$|(?:现场|現場|钢琴|鋼琴|伴奏|翻唱|纯音乐|純音樂)(?:版|版本)$`)
	liveWord         = regexp.MustCompile(`\blive\b`)
	backingWord      = regexp.MustCompile(`\baccompaniment\b`)
	pianoWord        = regexp.MustCompile(`\bpiano\b`)
	remixWord        = regexp.MustCompile(`\bremix\b`)
	djWord           = regexp.MustCompile(`\bdj\b`)
	coverWord        = regexp.MustCompile(`\bcover\b`)
	instrumentalWord = regexp.MustCompile(`\binstrumental\b`)
)

func titleParts(raw string) (string, version) {
	name := strings.TrimSpace(widthFold(raw))
	var versions version
	for name != "" {
		start := bracketTail(name)
		if start < 0 {
			for _, pattern := range []*regexp.Regexp{annotationTail, versionTail} {
				if span := pattern.FindStringIndex(name); span != nil {
					start = span[0]
					break
				}
			}
		}
		if start <= 0 {
			break
		}
		base := strings.TrimRightFunc(name[:start], func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune("-–—", r)
		})
		if base == "" {
			break
		}
		versions |= versionMarks(name[start:])
		name = base
	}
	return fold(name), versions
}

// bracketTail finds the matching opener of the final annotation, including
// nested parentheses in credits such as (feat. Artist (Live)).
func bracketTail(s string) int {
	var open, close rune
	switch {
	case strings.HasSuffix(s, ")"):
		open, close = '(', ')'
	case strings.HasSuffix(s, "]"):
		open, close = '[', ']'
	case strings.HasSuffix(s, "】"):
		open, close = '【', '】'
	default:
		return -1
	}
	depth := 0
	for i := len(s); i > 0; {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
		switch r {
		case close:
			depth++
		case open:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func versionMarks(note string) version {
	note = simplify(strings.ToLower(note))
	var versions version
	if liveWord.MatchString(note) || strings.Contains(note, "现场") {
		versions |= live
	}
	if backingWord.MatchString(note) || strings.Contains(note, "伴奏") {
		versions |= backing
	}
	if pianoWord.MatchString(note) || strings.Contains(note, "钢琴") {
		versions |= piano
	}
	if remixWord.MatchString(note) || strings.Contains(note, "混音") {
		versions |= remix
	}
	if djWord.MatchString(note) {
		versions |= dj
	}
	if coverWord.MatchString(note) || strings.Contains(note, "翻唱") || strings.Contains(note, "翻自") {
		versions |= cover
	}
	if instrumentalWord.MatchString(note) || strings.Contains(note, "纯音乐") {
		versions |= instrumental
	}
	return versions
}

func splitArtists(credit string) []string {
	parts := artistSeparator.Split(widthFold(credit), -1)
	var names []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			names = append(names, part)
		}
	}
	return names
}

func artistSet(credit []string) []string {
	var names []string
	for _, name := range credit {
		if name = fold(name); name != "" {
			names = append(names, simplify(name))
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Two characters can distinguish a short credit inside a longer spelling,
// such as an artist name written with an alias as a prefix.
const minArtistSubstring = 2

func shareArtist(a, b []string) bool {
	for _, name := range a {
		for _, other := range b {
			if name == other ||
				utf8.RuneCountInString(name) >= minArtistSubstring && strings.Contains(other, name) ||
				utf8.RuneCountInString(other) >= minArtistSubstring && strings.Contains(name, other) {
				return true
			}
		}
	}
	return false
}

func widthFold(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '　':
			return ' '
		case r >= '！' && r <= '～':
			return r - 0xFEE0
		}
		return r
	}, s)
}

func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || strings.ContainsRune("&+~=·", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

func simplify(s string) string {
	return strings.Map(func(r rune) rune {
		if simple, ok := traditional[r]; ok {
			return simple
		}
		return r
	}, s)
}
