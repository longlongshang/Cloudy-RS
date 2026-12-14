package ocr

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRecognizeWindows checks that native OCR preserves songs, artists, order and pixel bounds.
func TestRecognizeWindows(t *testing.T) {
	requireWindowsOCR(t)
	for _, tt := range []struct {
		file, language string
		rows           [][]string
	}{
		{"chinese.png", "zh-Hans", [][]string{{"晴天", "周杰伦"}, {"七里香", "周杰伦"}, {"后来", "刘若英"}}},
		{"japanese.png", "ja", [][]string{{"春日影", "CRYCHIC"}, {"夜に駆ける", "YOASOBI"}}},
		{"mixed.png", "zh-Hans", [][]string{{"稻香", "周杰伦"}, {"Hey Jude", "The Beatles"}, {"Love Story", "Taylor Swift"}}},
	} {
		t.Run(tt.file, func(t *testing.T) {
			file, err := os.Open("testdata/" + tt.file)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			src, err := png.Decode(file)
			if err != nil {
				t.Fatal(err)
			}
			// Exercise images whose pixel coordinates start away from (0, 0).
			img := image.NewRGBA(src.Bounds().Add(image.Pt(19, 320)))
			draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result, err := recognizeWindows(ctx, img, func(statics *winObject) (*winObject, error) {
				engine, err := engineForLanguage(statics, tt.language)
				if err == nil && engine == nil {
					t.Skipf("Windows OCR language %s is unavailable", tt.language)
				}
				return engine, err
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Lines) != len(tt.rows) {
				t.Fatalf("got %d lines, want %d: %+v", len(result.Lines), len(tt.rows), result.Lines)
			}
			for i, line := range result.Lines {
				rowBounds := image.Rect(img.Bounds().Min.X+25, img.Bounds().Min.Y+10+i*78,
					img.Bounds().Max.X, img.Bounds().Min.Y+78+i*78)
				if line.Bounds.Empty() || !line.Bounds.In(rowBounds) {
					t.Errorf("line %q has bounds %v outside row %v", line.Text, line.Bounds, rowBounds)
				}
				for _, want := range tt.rows[i] {
					// The Chinese engine can segment the first word as "H ey".
					if want == "Hey Jude" && strings.Contains(strings.ReplaceAll(line.Text, " ", ""), "HeyJude") {
						continue
					}
					if !strings.Contains(line.Text, want) {
						t.Errorf("line %q does not contain %q", line.Text, want)
					}
				}
			}
		})
	}
}

// TestJoinCJK checks that Windows OCR's character separators are removed without merging English words.
func TestJoinCJK(t *testing.T) {
	const text = "晴 天 - 周 杰 伦 / 夜 に 駆 け る - Taylor Swift / ス ー パ ー"
	const want = "晴天 - 周杰伦 / 夜に駆ける - Taylor Swift / スーパー"
	if got := joinCJK(text); got != want {
		t.Errorf("joinCJK(%q) = %q, want %q", text, got, want)
	}
}

// TestRecognizeWindowsProfile checks the public entry point on a blank screenshot.
func TestRecognizeWindowsProfile(t *testing.T) {
	requireWindowsOCR(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	result, err := Recognize(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Lines) != 0 {
		t.Fatalf("blank image produced text: %+v", result.Lines)
	}
}

func requireWindowsOCR(t *testing.T) {
	t.Helper()
	if err := Available(); errors.Is(err, ErrNoLanguage) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
}
