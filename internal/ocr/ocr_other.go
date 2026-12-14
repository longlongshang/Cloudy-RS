//go:build !windows && (!darwin || ios)

package ocr

import (
	"context"
	"image"
)

// Available reports whether the system can recognize text.
func Available() error { return ErrUnsupported }

// Recognize reads text from img using the system OCR service.
func Recognize(ctx context.Context, img image.Image) (Result, error) {
	return Result{}, ErrUnsupported
}
