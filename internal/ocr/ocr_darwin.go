//go:build !ios

package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"structs"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var visionTextClass = sync.OnceValue(func() objc.ID {
	_, err := purego.Dlopen("/System/Library/Frameworks/Vision.framework/Vision", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return 0
	}
	return objc.ID(objc.GetClass("VNRecognizeTextRequest"))
})

// Available reports whether macOS has Vision text recognition.
func Available() error {
	if visionTextClass() == 0 {
		return ErrUnsupported
	}
	return nil
}

// Recognize reads text from img using Apple's on-device Vision framework.
func Recognize(ctx context.Context, img image.Image) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := Available(); err != nil {
		return Result{}, err
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return Result{}, fmt.Errorf("ocr: encode image for Vision: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))

	request := visionTextClass().Send(objc.RegisterName("new"))
	defer request.Send(objc.RegisterName("release"))
	if err := configureVision(request); err != nil {
		return Result{}, fmt.Errorf("ocr: configure Vision text recognition: %w", err)
	}

	pixels := encoded.Bytes()
	data := objc.ID(objc.GetClass("NSData")).Send(objc.RegisterName("dataWithBytes:length:"), &pixels[0], uintptr(len(pixels)))
	options := objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionary"))
	handler := objc.ID(objc.GetClass("VNImageRequestHandler")).Send(objc.RegisterName("alloc")).
		Send(objc.RegisterName("initWithData:options:"), data, options)
	if handler == 0 {
		return Result{}, errors.New("ocr: Vision could not open the encoded image")
	}
	defer handler.Send(objc.RegisterName("release"))

	requests := objc.ID(objc.GetClass("NSArray")).Send(objc.RegisterName("arrayWithObject:"), request)
	var failure objc.ID
	ok := objc.Send[bool](handler, objc.RegisterName("performRequests:error:"), requests, &failure)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !ok {
		return Result{}, fmt.Errorf("ocr: perform Vision request: %w", visionError(failure))
	}
	lines := visionLines(request.Send(objc.RegisterName("results")), img.Bounds())
	sortLines(lines)
	return Result{Lines: lines}, nil
}

func configureVision(request objc.ID) error {
	const accurate = uintptr(0)
	revision := visionTextClass().Send(objc.RegisterName("currentRevision"))
	var failure objc.ID
	supported := visionTextClass().Send(objc.RegisterName("supportedRecognitionLanguagesForTextRecognitionLevel:revision:error:"),
		accurate, revision, &failure)
	if supported == 0 {
		return visionError(failure)
	}
	languages := objc.ID(objc.GetClass("NSMutableArray")).Send(objc.RegisterName("array"))
	nsString := objc.ID(objc.GetClass("NSString"))
	for _, tag := range []string{"zh-Hans", "zh-Hant", "ja", "en-US"} {
		language := nsString.Send(objc.RegisterName("stringWithUTF8String:"), tag)
		if objc.Send[bool](supported, objc.RegisterName("containsObject:"), language) {
			languages.Send(objc.RegisterName("addObject:"), language)
		}
	}
	request.Send(objc.RegisterName("setRevision:"), revision)
	request.Send(objc.RegisterName("setRecognitionLevel:"), accurate)
	request.Send(objc.RegisterName("setRecognitionLanguages:"), languages)
	request.Send(objc.RegisterName("setUsesLanguageCorrection:"), true)
	return nil
}

func visionError(failure objc.ID) error {
	description := failure.Send(objc.RegisterName("localizedDescription"))
	return errors.New(objc.Send[string](description, objc.RegisterName("UTF8String")))
}

func visionLines(observations objc.ID, bounds image.Rectangle) []Line {
	var lines []Line
	index := objc.RegisterName("objectAtIndex:")
	boundingBox := objc.RegisterName("boundingBox")
	topCandidates := objc.RegisterName("topCandidates:")
	stringValue := objc.RegisterName("string")
	utf8String := objc.RegisterName("UTF8String")
	count := uintptr(observations.Send(objc.RegisterName("count")))
	width, height := float64(bounds.Dx()), float64(bounds.Dy())
	for i := uintptr(0); i < count; i++ {
		observation := observations.Send(index, i)
		candidate := observation.Send(topCandidates, uintptr(1)).Send(objc.RegisterName("firstObject"))
		if candidate == 0 {
			continue
		}
		text := objc.Send[string](candidate.Send(stringValue), utf8String)
		rect := objc.Send[struct {
			_          structs.HostLayout
			x, y, w, h float64
		}](observation, boundingBox)
		// Vision's normalized coordinates start at the image's lower left.
		box := pixelBounds(rect.x*width, (1-rect.y-rect.h)*height, (rect.x+rect.w)*width, (1-rect.y)*height, bounds)
		lines = append(lines, Line{Text: text, Bounds: box})
	}
	return lines
}
