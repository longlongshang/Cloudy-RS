package automix

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"netease-music-mygo/internal/onnx"
)

// The helper is Cloudy itself started with HelperFlag: it reads requests
// on its standard input and answers on its standard output, one at a time,
// and quits when the app closes its input or after idleExit with nothing
// to do, giving back all the runtime took. It never opens a window.
//
// A message is a little-endian uint32 the length of a JSON header, the
// header, then the header's n float32 samples, little-endian.

// HelperFlag is the argument that starts Cloudy as the helper.
const HelperFlag = "--automix-helper"

// idleExit is how long the helper waits for work before it quits.
const idleExit = 60 * time.Second

type request struct {
	Op   string `json:"op"`             // "beats" or "stems"
	N    int    `json:"n"`              // samples that follow
	Rate int    `json:"rate,omitempty"` // of stems' samples, two channels
	Path string `json:"path,omitempty"` // where stems are written
}

type response struct {
	Err   string `json:"err,omitempty"`
	Grid  *Grid  `json:"grid,omitempty"`
	Stems *Stems `json:"stems,omitempty"`
	N     int    `json:"n"`
}

// IsHelper reports whether args start the helper.
func IsHelper(args []string) bool { return len(args) > 1 && args[1] == HelperFlag }

// Serve is the helper's main: args are HelperFlag, the runtime library,
// the models' directory and how many threads to run on.
func Serve(args []string, in io.Reader, out io.Writer) error {
	if len(args) < 5 {
		return errors.New("automix: helper arguments")
	}
	lib, dir := args[2], args[3]
	threads := 1
	fmt.Sscan(args[4], &threads)
	lowerPriority()
	var beat *beatModel
	var demucs *demucsModel
	defer func() {
		if beat != nil {
			beat.close()
		}
		if demucs != nil {
			demucs.close()
		}
	}()
	r := bufio.NewReaderSize(in, 1<<20)
	w := bufio.NewWriterSize(out, 1<<16)
	reqs := make(chan request)
	samples := make(chan []float32)
	errs := make(chan error, 1)
	go func() {
		for {
			q, data, err := readMessage(r)
			if err != nil {
				errs <- err
				return
			}
			reqs <- q
			samples <- data
		}
	}()
	idle := time.NewTimer(idleExit)
	for {
		var q request
		select {
		case q = <-reqs:
		case err := <-errs:
			if err == io.EOF {
				return nil
			}
			return err
		case <-idle.C:
			return nil
		}
		data := <-samples
		var res response
		switch q.Op {
		case "beats":
			if beat == nil {
				var err error
				if err = onnx.Load(lib); err == nil {
					beat, err = openBeatModel(filepath.Join(dir, beatFile.Name), threads)
				}
				if err != nil {
					res.Err = err.Error()
					break
				}
			}
			g, err := beat.beats(data)
			if err != nil {
				res.Err = err.Error()
			} else {
				res.Grid = &g
			}
		case "stems":
			if demucs == nil {
				var err error
				if err = onnx.Load(lib); err == nil {
					demucs, err = openDemucs(dir, threads)
				}
				if err != nil {
					res.Err = err.Error()
					break
				}
			}
			s, err := demucs.stems(data, q.Rate, q.Path)
			if err != nil {
				res.Err = err.Error()
			} else {
				res.Stems = &s
			}
		default:
			res.Err = "automix: unknown request " + q.Op
		}
		if err := writeMessage(w, res, nil); err != nil {
			return err
		}
		idle.Reset(idleExit)
	}
}

// readMessage reads a header into a request and the samples after it.
func readMessage(r io.Reader) (request, []float32, error) {
	var q request
	data, err := readFrame(r, &q, func() int { return q.N })
	return q, data, err
}

func readFrame(r io.Reader, head any, n func() int) ([]float32, error) {
	var size uint32
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return nil, err
	}
	if size > 1<<20 {
		return nil, errors.New("automix: header too long")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, unexpected(err)
	}
	if err := json.Unmarshal(b, head); err != nil {
		return nil, err
	}
	k := n()
	if k < 0 || k > 1<<28 {
		return nil, errors.New("automix: too many samples")
	}
	raw := make([]byte, 4*k)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, unexpected(err)
	}
	data := make([]float32, k)
	for i := range data {
		data[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	return data, nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// writeMessage writes head, which says how many samples follow, and data.
func writeMessage(w *bufio.Writer, head any, data []float32) error {
	b, err := json.Marshal(head)
	if err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(len(b))); err != nil {
		return err
	}
	w.Write(b)
	var four [4]byte
	for _, v := range data {
		binary.LittleEndian.PutUint32(four[:], math.Float32bits(v))
		w.Write(four[:])
	}
	return w.Flush()
}

// Threads is how many threads the helper runs a model on: a quarter of the
// cores, at least one and at most four.
func Threads() int { return min(max(runtime.NumCPU()/4, 1), 4) }

// RunHelper serves as the helper on the process's own input and output,
// and exits.
func RunHelper() {
	if err := Serve(os.Args, os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
