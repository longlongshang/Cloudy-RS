package ocr

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iidOCRStatics    = windows.GUID{Data1: 0x5bffa85a, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	iidLanguage      = windows.GUID{Data1: 0x9b0252ac, Data2: 0x0c27, Data3: 0x44f8, Data4: [8]byte{0xb7, 0x92, 0x97, 0x93, 0xfb, 0x66, 0xc6, 0x3e}}
	iidBufferFactory = windows.GUID{Data1: 0x71af914d, Data2: 0xc10f, Data3: 0x484b, Data4: [8]byte{0xbc, 0x50, 0x14, 0xbc, 0x62, 0x3b, 0x3a, 0x27}}
	iidBufferBytes   = windows.GUID{Data1: 0x905a0fef, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0x00, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidBitmapStatics = windows.GUID{Data1: 0xdf0385db, Data2: 0x672f, Data3: 0x4a9d, Data4: [8]byte{0x80, 0x6e, 0xc2, 0x44, 0x2f, 0x34, 0x3e, 0x86}}
	iidAsyncInfo     = windows.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

func ocrFactory() (*winObject, error) {
	statics, err := factory("Windows.Media.Ocr.OcrEngine", &iidOCRStatics)
	if err == classMissing {
		return nil, ErrUnsupported
	}
	if err != nil {
		return nil, fmt.Errorf("ocr: activate OcrEngine: %w", err)
	}
	return statics, nil
}

func engineForLanguage(statics *winObject, tag string) (*winObject, error) {
	languages, err := factory("Windows.Globalization.Language", &iidLanguage)
	if err != nil {
		return nil, err
	}
	defer languages.release()
	h, err := makeHString(tag)
	if err != nil {
		return nil, err
	}
	defer windowsDeleteString.Call(h)
	language, err := languages.objectArg(6, h) // ILanguageFactory.CreateLanguage
	if err != nil {
		return nil, err
	}
	defer language.release()
	return statics.objectArg(9, uintptr(unsafe.Pointer(language))) // TryCreateFromLanguage
}

func profileEngine(statics *winObject) (*winObject, error) {
	if engine, err := statics.object(10); err == nil && engine != nil { // TryCreateFromUserProfileLanguages
		return engine, nil
	}
	for _, tag := range []string{"zh-Hans", "ja", "en-US"} {
		if engine, err := engineForLanguage(statics, tag); err != nil || engine != nil {
			return engine, err
		}
	}

	// The machine can have an OCR language outside the profile and our preferred list.
	installed, err := statics.object(7) // AvailableRecognizerLanguages
	if err != nil {
		return nil, err
	}
	defer installed.release()
	var count uint32
	if err := installed.get(7, unsafe.Pointer(&count)); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrNoLanguage
	}
	language, err := installed.objectArg(6, 0)
	if err != nil {
		return nil, err
	}
	defer language.release()
	return statics.objectArg(9, uintptr(unsafe.Pointer(language)))
}

// Available reports whether Windows can create an OCR engine.
func Available() error {
	stop, err := startWinRT()
	if err != nil {
		return err
	}
	defer stop()
	statics, err := ocrFactory()
	if err != nil {
		return err
	}
	defer statics.release()
	engine, err := profileEngine(statics)
	if err == ErrNoLanguage {
		return err
	}
	if err != nil {
		return fmt.Errorf("ocr: create engine: %w", err)
	}
	engine.release()
	return nil
}

// Recognize reads text from img using Windows OCR.
func Recognize(ctx context.Context, img image.Image) (Result, error) {
	return recognizeWindows(ctx, img, profileEngine)
}

func recognizeWindows(ctx context.Context, img image.Image, newEngine func(*winObject) (*winObject, error)) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	stop, err := startWinRT()
	if err != nil {
		return Result{}, err
	}
	defer stop()
	statics, err := ocrFactory()
	if err != nil {
		return Result{}, err
	}
	defer statics.release()
	engine, err := newEngine(statics)
	if err != nil {
		return Result{}, fmt.Errorf("ocr: create engine: %w", err)
	}
	defer engine.release()

	bounds := img.Bounds()
	var limit uint32
	if err := statics.get(6, unsafe.Pointer(&limit)); err != nil { // MaxImageDimension
		return Result{}, fmt.Errorf("ocr: get image dimension limit: %w", err)
	}
	if bounds.Empty() || bounds.Dx() > int(limit) || bounds.Dy() > int(limit) {
		return Result{}, fmt.Errorf("ocr: image dimensions %dx%d must be between 1 and %d pixels", bounds.Dx(), bounds.Dy(), limit)
	}
	bitmap, err := softwareBitmap(img)
	if err != nil {
		return Result{}, fmt.Errorf("ocr: create SoftwareBitmap: %w", err)
	}
	defer bitmap.release()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	operation, err := engine.objectArg(6, uintptr(unsafe.Pointer(bitmap))) // RecognizeAsync
	if err != nil {
		return Result{}, fmt.Errorf("ocr: RecognizeAsync: %w", err)
	}
	defer operation.release()
	result, err := waitForOCR(ctx, operation)
	if err != nil {
		return Result{}, fmt.Errorf("ocr: wait for recognition: %w", err)
	}
	defer result.release()
	lines, err := readWindowsLines(result, bounds)
	if err != nil {
		return Result{}, fmt.Errorf("ocr: read recognized lines: %w", err)
	}
	sortLines(lines)
	return Result{Lines: lines}, nil
}

func softwareBitmap(img image.Image) (*winObject, error) {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	size := width * height * 4
	bufferFactory, err := factory("Windows.Storage.Streams.Buffer", &iidBufferFactory)
	if err != nil {
		return nil, err
	}
	defer bufferFactory.release()
	buffer, err := bufferFactory.objectArg(6, uintptr(size)) // IBufferFactory.Create
	if err != nil {
		return nil, err
	}
	defer buffer.release()
	hr, _, _ := syscall.SyscallN(buffer.vtable[8], uintptr(unsafe.Pointer(buffer)), uintptr(size)) // IBuffer.put_Length
	if err := hresult(hr); err != nil {
		return nil, err
	}
	access, err := buffer.query(&iidBufferBytes)
	if err != nil {
		return nil, err
	}
	defer access.release()
	var data *byte
	if err := access.get(3, unsafe.Pointer(&data)); err != nil { // IBufferByteAccess.Buffer
		return nil, err
	}
	pixels := unsafe.Slice(data, size)
	rgba := &image.RGBA{Pix: pixels, Stride: width * 4, Rect: bounds}
	draw.Draw(rgba, bounds, image.White, image.Point{}, draw.Src)
	draw.Draw(rgba, bounds, img, bounds.Min, draw.Over)
	for i := 0; i < len(pixels); i += 4 {
		pixels[i], pixels[i+2] = pixels[i+2], pixels[i]
	}

	statics, err := factory("Windows.Graphics.Imaging.SoftwareBitmap", &iidBitmapStatics)
	if err != nil {
		return nil, err
	}
	defer statics.release()
	const bgra8 = 87
	var bitmap *winObject
	// ISoftwareBitmapStatics.CreateCopyFromBuffer
	hr, _, _ = syscall.SyscallN(statics.vtable[9], uintptr(unsafe.Pointer(statics)),
		uintptr(unsafe.Pointer(buffer)), bgra8, uintptr(width), uintptr(height), uintptr(unsafe.Pointer(&bitmap)))
	return bitmap, hresult(hr)
}

func waitForOCR(ctx context.Context, operation *winObject) (*winObject, error) {
	info, err := operation.query(&iidAsyncInfo)
	if err != nil {
		return nil, err
	}
	defer info.release()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status int32
		if err := info.get(7, unsafe.Pointer(&status)); err != nil { // IAsyncInfo.Status
			return nil, err
		}
		const started = 0
		if status != started {
			defer syscall.SyscallN(info.vtable[10], uintptr(unsafe.Pointer(info))) // IAsyncInfo.Close
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return operation.object(8) // IAsyncOperation.GetResults also returns the terminal HRESULT.
		}
		select {
		case <-ctx.Done():
			syscall.SyscallN(info.vtable[9], uintptr(unsafe.Pointer(info))) // IAsyncInfo.Cancel
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func readWindowsLines(result *winObject, bounds image.Rectangle) ([]Line, error) {
	lines, err := result.object(6) // IOcrResult.Lines
	if err != nil {
		return nil, err
	}
	defer lines.release()
	var out []Line
	err = lines.each(func(line *winObject) error {
		text, err := line.text(7) // IOcrLine.Text
		if err != nil {
			return err
		}
		words, err := line.object(6) // IOcrLine.Words
		if err != nil {
			return err
		}
		defer words.release()
		var box image.Rectangle
		if err := words.each(func(word *winObject) error {
			var rect struct{ x, y, width, height float32 }
			if err := word.get(6, unsafe.Pointer(&rect)); err != nil { // IOcrWord.BoundingRect
				return err
			}
			x, y := float64(rect.x), float64(rect.y)
			box = box.Union(pixelBounds(x, y, x+float64(rect.width), y+float64(rect.height), bounds))
			return nil
		}); err != nil {
			return err
		}
		out = append(out, Line{Text: joinCJK(text), Bounds: box})
		return nil
	})
	return out, err
}

func joinCJK(text string) string {
	fields := strings.Fields(text)
	var joined strings.Builder
	var previous rune
	for i, field := range fields {
		first, _ := utf8.DecodeRuneInString(field)
		if i > 0 && !(isCJK(previous) && isCJK(first)) {
			joined.WriteByte(' ')
		}
		joined.WriteString(field)
		previous, _ = utf8.DecodeLastRuneInString(field)
	}
	return joined.String()
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r == 'ー'
}
