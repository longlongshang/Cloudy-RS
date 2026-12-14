// Package onnx runs ONNX models on the CPU through ONNX Runtime's C API,
// called with purego, so the app stays free of cgo. It loads the
// onnxruntime library the captions download already brings
// (internal/speech), and asks it for version 22 of the API: the library
// shipped is newer, and the API table only ever grows, so the slots below,
// counted from onnxruntime_c_api.h of 1.22, hold in it.
//
// Only what the automix models need is here: float tensors in, float
// tensors out, one session at a time.
package onnx

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// apiVersion is ORT_API_VERSION of the header the slots are counted from.
const apiVersion = 22

// Slots of struct OrtApi, in the order onnxruntime_c_api.h declares them.
const (
	slotGetErrorMessage       = 2
	slotCreateEnv             = 3
	slotCreateSession         = 7
	slotRun                   = 9
	slotCreateSessionOptions  = 10
	slotDisableMemPattern     = 17
	slotDisableCpuMemArena    = 19
	slotSetGraphOptimization  = 23
	slotSetIntraOpNumThreads  = 24
	slotSetInterOpNumThreads  = 25
	slotCreateTensorWithData  = 49
	slotGetTensorMutableData  = 51
	slotGetDimensionsCount    = 61
	slotGetDimensions         = 62
	slotGetTensorTypeAndShape = 65
	slotCreateCpuMemoryInfo   = 69
	slotReleaseEnv            = 92
	slotReleaseStatus         = 93
	slotReleaseMemoryInfo     = 94
	slotReleaseSession        = 95
	slotReleaseValue          = 96
	slotReleaseTypeAndShape   = 99
	slotReleaseSessionOptions = 100
	slotCount                 = 101
)

const (
	loggingWarning  = 2  // ORT_LOGGING_LEVEL_WARNING
	optimizeAll     = 99 // ORT_ENABLE_ALL
	deviceAllocator = 0  // OrtDeviceAllocator
	memTypeDefault  = 0  // OrtMemTypeDefault
	elementFloat    = 1  // ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT
)

// api is the loaded runtime: its function table and the one environment.
var api struct {
	once sync.Once
	err  error
	fn   [slotCount]uintptr
	env  uintptr
	mem  uintptr
}

// ErrNoRuntime says the library has no API of the version asked for.
var ErrNoRuntime = errors.New("onnx: the runtime has no API version 22")

// Load loads the onnxruntime library at path, once per process. Later
// calls return the first call's result, whatever path they give.
func Load(path string) error {
	api.once.Do(func() { api.err = load(path) })
	return api.err
}

func load(path string) error {
	h, err := openLibrary(path)
	if err != nil {
		return fmt.Errorf("onnx: loading %s: %w", path, err)
	}
	base, err := librarySymbol(h, "OrtGetApiBase")
	if err != nil {
		return fmt.Errorf("onnx: %w", err)
	}
	b, _, _ := purego.SyscallN(base)
	if b == 0 {
		return ErrNoRuntime
	}
	// struct OrtApiBase { GetApi(uint32_t); GetVersionString(void); }
	getAPI := *(*uintptr)(cptr(b))
	t, _, _ := purego.SyscallN(getAPI, apiVersion)
	if t == 0 {
		return ErrNoRuntime
	}
	api.fn = *(*[slotCount]uintptr)(cptr(t))
	id := cstr("cloudy")
	if err := call(slotCreateEnv, loggingWarning, ptr(id), ptr(&api.env)); err != nil {
		return err
	}
	return call(slotCreateCpuMemoryInfo, deviceAllocator, memTypeDefault, ptr(&api.mem))
}

// call calls slot with args and turns the OrtStatus it returns into an
// error.
func call(slot int, args ...uintptr) error {
	st, _, _ := purego.SyscallN(api.fn[slot], args...)
	if st == 0 {
		return nil
	}
	msg, _, _ := purego.SyscallN(api.fn[slotGetErrorMessage], st)
	err := fmt.Errorf("onnx: %s", goString(msg))
	purego.SyscallN(api.fn[slotReleaseStatus], st)
	return err
}

func release(slot int, p uintptr) {
	if p != 0 {
		purego.SyscallN(api.fn[slot], p)
	}
}

// Options are how a session runs.
type Options struct {
	Threads int // intra-op threads; 0 leaves the runtime's choice
	// Lean turns the memory arena and the memory pattern off: slower, but
	// a model's peak stays near what one run needs.
	Lean bool
	// Plain turns the graph optimizations off.
	Plain bool
}

// Session is one loaded model.
type Session struct {
	mu sync.Mutex
	s  uintptr
}

// Open loads the model at path. Load must have succeeded.
func Open(path string, o Options) (*Session, error) {
	if api.err != nil || api.env == 0 {
		return nil, errors.New("onnx: the runtime is not loaded")
	}
	var opts uintptr
	if err := call(slotCreateSessionOptions, ptr(&opts)); err != nil {
		return nil, err
	}
	defer release(slotReleaseSessionOptions, opts)
	steps := []func() error{
		func() error { return call(slotSetGraphOptimization, opts, uintptr(o.optimize())) },
		func() error { return call(slotSetInterOpNumThreads, opts, 1) },
	}
	if o.Threads > 0 {
		steps = append(steps, func() error { return call(slotSetIntraOpNumThreads, opts, uintptr(o.Threads)) })
	}
	if o.Lean {
		steps = append(steps,
			func() error { return call(slotDisableCpuMemArena, opts) },
			func() error { return call(slotDisableMemPattern, opts) })
	}
	for _, f := range steps {
		if err := f(); err != nil {
			return nil, err
		}
	}
	p := modelPath(path)
	s := &Session{}
	if p == nil {
		return nil, fmt.Errorf("onnx: bad model path %q", path)
	}
	err := call(slotCreateSession, api.env, uintptr(p), opts, ptr(&s.s))
	runtime.KeepAlive(p)
	if err != nil {
		return nil, err
	}
	runtime.SetFinalizer(s, (*Session).Close)
	return s, nil
}

// Close frees the session.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	release(slotReleaseSession, s.s)
	s.s = 0
}

// Tensor is a float tensor: its shape and its values, row-major.
type Tensor struct {
	Shape []int64
	Data  []float32
}

// A Value is a tensor held by the runtime, of any element type: one made
// of a Tensor, or one a model gave, to pass on to another as it is.
type Value struct {
	v    uintptr
	data []float32 // what a value made of a Tensor reads, kept alive
}

// NewValue is a value of t, which it reads in place: t.Data must not
// change while the value is used.
func NewValue(t Tensor) (*Value, error) {
	n := int64(1)
	for _, d := range t.Shape {
		n *= d
	}
	if n != int64(len(t.Data)) || n == 0 {
		return nil, fmt.Errorf("onnx: %d values for shape %v", len(t.Data), t.Shape)
	}
	v := &Value{data: t.Data}
	if err := call(slotCreateTensorWithData, api.mem, ptr(&t.Data[0]), uintptr(4*n),
		ptr(&t.Shape[0]), uintptr(len(t.Shape)), elementFloat, ptr(&v.v)); err != nil {
		return nil, err
	}
	return v, nil
}

// Release frees the value.
func (v *Value) Release() {
	if v != nil {
		release(slotReleaseValue, v.v)
		v.v, v.data = 0, nil
	}
}

// Tensor copies the value out, a float tensor.
func (v *Value) Tensor() (Tensor, error) { return read(v.v) }

// RunValues runs the model on the named values and returns the named
// outputs, in the order asked for, for the caller to release.
func (s *Session) RunValues(inNames []string, in []*Value, outNames []string) ([]*Value, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.s == 0 {
		return nil, errors.New("onnx: the session is closed")
	}
	if len(inNames) != len(in) || len(in) == 0 || len(outNames) == 0 {
		return nil, errors.New("onnx: inputs and names do not match")
	}
	vals := make([]uintptr, len(in))
	for i, v := range in {
		vals[i] = v.v
	}
	var keep cstrings
	inN := make([]*byte, len(inNames))
	for i, n := range inNames {
		inN[i] = keep.of(n)
	}
	outN := make([]*byte, len(outNames))
	for i, n := range outNames {
		outN[i] = keep.of(n)
	}
	outs := make([]uintptr, len(outNames))
	err := call(slotRun, s.s, 0, ptr(&inN[0]), ptr(&vals[0]), uintptr(len(vals)),
		ptr(&outN[0]), uintptr(len(outN)), ptr(&outs[0]))
	runtime.KeepAlive(in)
	runtime.KeepAlive(keep)
	if err != nil {
		for _, v := range outs {
			release(slotReleaseValue, v)
		}
		return nil, err
	}
	res := make([]*Value, len(outs))
	for i, v := range outs {
		res[i] = &Value{v: v}
	}
	return res, nil
}

// Run runs the model on the named inputs and returns the named outputs, in
// the order asked for.
func (s *Session) Run(inNames []string, in []Tensor, outNames []string) ([]Tensor, error) {
	vals := make([]*Value, len(in))
	defer func() {
		for _, v := range vals {
			v.Release()
		}
	}()
	for i, t := range in {
		v, err := NewValue(t)
		if err != nil {
			return nil, fmt.Errorf("onnx: %s: %w", inNames[min(i, len(inNames)-1)], err)
		}
		vals[i] = v
	}
	outs, err := s.RunValues(inNames, vals, outNames)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, v := range outs {
			v.Release()
		}
	}()
	res := make([]Tensor, len(outs))
	for i, v := range outs {
		t, err := v.Tensor()
		if err != nil {
			return nil, err
		}
		res[i] = t
	}
	return res, nil
}

// read copies a float tensor out of the runtime's memory.
func read(v uintptr) (Tensor, error) {
	var info uintptr
	if err := call(slotGetTensorTypeAndShape, v, ptr(&info)); err != nil {
		return Tensor{}, err
	}
	defer release(slotReleaseTypeAndShape, info)
	var rank uintptr
	if err := call(slotGetDimensionsCount, info, ptr(&rank)); err != nil {
		return Tensor{}, err
	}
	shape := make([]int64, rank)
	n := int64(1)
	if rank > 0 {
		if err := call(slotGetDimensions, info, ptr(&shape[0]), rank); err != nil {
			return Tensor{}, err
		}
	}
	for _, d := range shape {
		n *= d
	}
	var data uintptr
	if err := call(slotGetTensorMutableData, v, ptr(&data)); err != nil {
		return Tensor{}, err
	}
	out := make([]float32, n)
	if n > 0 {
		copy(out, unsafe.Slice((*float32)(cptr(data)), n))
	}
	return Tensor{Shape: shape, Data: out}, nil
}

func ptr[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }

// cstrings keeps the C strings of one call alive until it returns.
type cstrings [][]byte

func (cs *cstrings) of(s string) *byte {
	b := append([]byte(s), 0)
	*cs = append(*cs, b)
	return &b[0]
}

func cstr(s string) *byte { b := append([]byte(s), 0); return &b[0] }

func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	var n int
	for *(*byte)(cptr(p + uintptr(n))) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(cptr(p)), n))
}

// cptr turns an address the runtime returned, in its own memory and not
// Go's, into a pointer.
func cptr(u uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&u)) }

// optimize is the graph optimization level: all, unless Plain.
func (o Options) optimize() int {
	if o.Plain {
		return 0
	}
	return optimizeAll
}
