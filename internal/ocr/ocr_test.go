package ocr

import (
	"image"
	"testing"
)

// TestSortLines checks that baseline differences do not reverse fragments on a row.
func TestSortLines(t *testing.T) {
	lines := []Line{
		{"bottom", image.Rect(0, 25, 40, 45)},
		{"right", image.Rect(70, 0, 100, 20)},
		{"left", image.Rect(5, 4, 40, 21)},
	}
	sortLines(lines)
	if lines[0].Text != "left" || lines[1].Text != "right" || lines[2].Text != "bottom" {
		t.Fatalf("unexpected reading order: %+v", lines)
	}
}
