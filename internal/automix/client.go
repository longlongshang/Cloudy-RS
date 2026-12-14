package automix

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
)

// An Analyzer asks the helper for what the models hear, starting it when
// it is not running: one request at a time, in the order they come.
type Analyzer struct {
	exe, lib, dir string
	threads       int

	mu  sync.Mutex
	cmd *exec.Cmd
	in  io.WriteCloser
	w   *bufio.Writer
	r   *bufio.Reader
}

// NewAnalyzer is an Analyzer whose helper is the executable exe, running
// the runtime library lib on the models in dir.
func NewAnalyzer(exe, lib, dir string) *Analyzer {
	return &Analyzer{exe: exe, lib: lib, dir: dir, threads: Threads()}
}

// Beats finds the beats and the bar lines of mono, at BeatRate. A helper
// that quit while idle is started again; one that does not answer before
// ctx ends is stopped.
func (a *Analyzer) Beats(ctx context.Context, mono []float32) (Grid, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var res response
	err := a.ask(ctx, request{Op: "beats", N: len(mono)}, mono, &res)
	if errors.Is(err, errGone) {
		err = a.ask(ctx, request{Op: "beats", N: len(mono)}, mono, &res)
	}
	if err != nil {
		return Grid{}, err
	}
	if res.Err != "" {
		return Grid{}, errors.New(res.Err)
	}
	if res.Grid == nil {
		return Grid{}, errors.New("automix: no grid")
	}
	return *res.Grid, nil
}

// Stems parts pcm, two channels interleaved at rate, into its drums, bass
// and vocals, written to path (StemsPerFrame int16 a frame), and says
// where its vocals are.
func (a *Analyzer) Stems(ctx context.Context, pcm []float32, rate int, path string) (Stems, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := request{Op: "stems", N: len(pcm), Rate: rate, Path: path}
	var res response
	err := a.ask(ctx, q, pcm, &res)
	if errors.Is(err, errGone) {
		err = a.ask(ctx, q, pcm, &res)
	}
	if err != nil {
		return Stems{}, err
	}
	if res.Err != "" {
		return Stems{}, errors.New(res.Err)
	}
	if res.Stems == nil {
		return Stems{}, errors.New("automix: no stems")
	}
	return *res.Stems, nil
}

// errGone says the helper was not there to take the request: it quit.
var errGone = errors.New("automix: the helper quit")

// ask sends q and data and reads the answer into res.
func (a *Analyzer) ask(ctx context.Context, q request, data []float32, res *response) error {
	if a.cmd == nil {
		if err := a.start(); err != nil {
			return err
		}
	}
	done := make(chan error, 1)
	go func() {
		if err := writeMessage(a.w, q, data); err != nil {
			done <- errGone
			return
		}
		_, err := readFrame(a.r, res, func() int { return res.N })
		if err == io.EOF {
			err = errGone
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			a.stop()
		}
		return err
	case <-ctx.Done():
		// Its answer would come too late to use, and it holds the
		// pipe: it goes, and the next request starts another.
		a.stop()
		<-done
		return ctx.Err()
	}
}

func (a *Analyzer) start() error {
	cmd := exec.Command(a.exe, HelperFlag, a.lib, a.dir, strconv.Itoa(a.threads))
	hide(cmd)
	cmd.Stderr = nil
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	a.cmd, a.in = cmd, in
	a.w, a.r = bufio.NewWriterSize(in, 1<<16), bufio.NewReaderSize(out, 1<<16)
	return nil
}

func (a *Analyzer) stop() {
	if a.cmd == nil {
		return
	}
	a.in.Close()
	if a.cmd.Process != nil {
		a.cmd.Process.Kill()
	}
	a.cmd.Wait()
	a.cmd = nil
}

// Close stops the helper.
func (a *Analyzer) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stop()
}

// Executable is the app's own executable, which is the helper.
func Executable() (string, error) { return os.Executable() }
