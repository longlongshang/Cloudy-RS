package lyrics

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"netease-music-mygo/internal/rustcore"
)

// Every line and word must match the original parser, including ordering of
// duplicate timestamps, stray brackets, whitespace and out-of-range times.
func TestRustLyricsMatchGo(t *testing.T) {
	if !rustcore.Active() {
		t.Skip("requires cloudy_core.dll")
	}
	check := func(s string, timed bool) {
		t.Helper()
		parser := parseLRCGo
		if timed {
			parser = parseYRCGo
		}
		got, ok := parseNative(s, timed)
		if !ok {
			t.Fatalf("native parser unexpectedly declined %q", s)
		}
		if want := parser(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("timed=%v input=%q\nRust: %#v\nGo: %#v", timed, s, got, want)
		}
	}
	for _, timed := range []bool{false, true} {
		for _, input := range []string{
			"", "no timestamps", "[0:0]", "[00:05.1] 我\n[0:1:00001][0:5.10] a \r\n[0:1.00001]🌧",
			"[0:9.99999999999999999999999]\t中\u3000\n[999999999999999999999:99]a",
			"[55,5](0,1,0) (1,2,9)一(2,3,0)\t(3,4,0) (4,5,0)二\r\n[1,0](0,0,0)空",
			"[0,0](0,0,0)(1,2,0)🪐(3,0,0)(4,0,0) \n[4,5](2,3,0)  ",
		} {
			check(input, timed)
		}
	}
	rng := rand.New(rand.NewPCG(17, 82))
	chunks := []string{"[0:4]", "[0:0.04]", "[", "]", "(", ")", "[1000,2000]", "(42,51,0)", "(2,1,8) ", "hi", "猫", "\t", "💫", "\x00", "\n", "\r", "1", ":", ".", "[a:b]", "　"}
	for range 500 {
		var s strings.Builder
		for range 40 {
			s.WriteString(chunks[rng.IntN(len(chunks))])
		}
		check(s.String(), false)
		check(s.String(), true)
	}
	invalid := "[0:2]\xff"
	if _, ok := parseNative(invalid, false); ok || !reflect.DeepEqual(parseLRC(invalid), parseLRCGo(invalid)) {
		t.Fatal("invalid UTF-8 must use the Go parser without losing bytes")
	}
}

// Compare complete host calls, including allocation, the DLL boundary and sorting.
func BenchmarkLyricsParsers(b *testing.B) {
	if !rustcore.Active() {
		b.Skip("requires cloudy_core.dll")
	}
	var lrc, yrc strings.Builder
	for i := range 160 {
		start := i * 2000
		fmt.Fprintf(&lrc, "[%02d:%02d.123]夜空中的星星 Cloudy\n", i/30, i*2%60)
		fmt.Fprintf(&yrc, "[%d,2000]", start)
		for j, word := range []string{"夜", "空", "中", "的", "星", "星", " ", "Cloudy"} {
			fmt.Fprintf(&yrc, "(%d,250,0)%s", start+j*250, word)
		}
		yrc.WriteByte('\n')
	}
	for _, test := range []struct {
		name, text string
		parse      func(string) []Line
	}{
		{"LRC/Go", lrc.String(), parseLRCGo}, {"LRC/Rust", lrc.String(), parseLRC},
		{"YRC/Go", yrc.String(), parseYRCGo}, {"YRC/Rust", yrc.String(), parseYRC},
	} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if len(test.parse(test.text)) != 160 {
					b.Fatal("incomplete parse")
				}
			}
		})
	}
}
