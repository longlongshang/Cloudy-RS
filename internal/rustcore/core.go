// Package rustcore connects the desktop player to Cloudy-RS. Both sides
// borrow caller-owned buffers only for the duration of each synchronous call.
package rustcore

// Mark matches src/lyrics.rs. Text is a UTF-8 byte span in the original input.
// A row precedes its Words records. Spaces belongs to an individual word.
type Mark struct {
	Start, End                    int64
	Offset, Length, Words, Spaces uint32
}

const (
	LRC = 1
	YRC = 2
)

// Set with -ldflags=-X in integration tests, whose executables live in
// temporary directories. A missing or incompatible library then fails the run.
var linkedLibrary string

// The Go backend also keeps development and unsupported platforms usable.
var (
	parse     func(format int, text string, marks []Mark) int
	transform func([]complex128) bool
)

func Active() bool { return parse != nil && transform != nil }

// Parse returns the number of marks or -1 if the Go parser should take over.
func Parse(format int, text string, marks []Mark) int {
	if !Active() || len(text) == 0 || len(marks) == 0 || uint64(len(text)) > 1<<32-1 {
		return -1
	}
	return parse(format, text, marks)
}
