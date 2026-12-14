// Package ocr reads text from images using the operating system's offline OCR.
package ocr

import (
	"errors"
	"image"
	"math"
	"sort"
)

var (
	// ErrUnsupported indicates that the system OCR service is unavailable.
	ErrUnsupported = errors.New("ocr: system OCR is unavailable")
	// ErrNoLanguage indicates that Windows has no installed OCR languages.
	ErrNoLanguage = errors.New("ocr: no OCR language installed")
)

// Result contains the recognized lines in reading order.
type Result struct {
	Lines []Line
}

// Line is recognized text and its pixel bounds in the input image's coordinates.
type Line struct {
	Text   string
	Bounds image.Rectangle
}

func pixelBounds(x0, y0, x1, y1 float64, bounds image.Rectangle) image.Rectangle {
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1))).
		Add(bounds.Min).Intersect(bounds)
}

func sortLines(lines []Line) {
	center := func(r image.Rectangle) int { return r.Min.Y + r.Dy()/2 }
	sort.SliceStable(lines, func(i, j int) bool {
		return center(lines[i].Bounds) < center(lines[j].Bounds)
	})
	for first := 0; first < len(lines); {
		anchor := lines[first].Bounds
		end := first + 1
		for end < len(lines) {
			next := lines[end].Bounds
			// Group fragments on the same row despite small baseline differences.
			if center(next)-center(anchor) > min(anchor.Dy(), next.Dy())/2 {
				break
			}
			end++
		}
		row := lines[first:end]
		sort.SliceStable(row, func(i, j int) bool { return row[i].Bounds.Min.X < row[j].Bounds.Min.X })
		first = end
	}
}
