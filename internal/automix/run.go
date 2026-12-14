package automix

import (
	"errors"
	"fmt"

	"netease-music-mygo/internal/onnx"
)

// beatModel runs Beat This!.
type beatModel struct{ s *onnx.Session }

func openBeatModel(path string, threads int) (*beatModel, error) {
	s, err := onnx.Open(path, onnx.Options{Threads: threads, Lean: true})
	if err != nil {
		return nil, err
	}
	return &beatModel{s: s}, nil
}

func (m *beatModel) close() { m.s.Close() }

// beats finds the beats of mono, at BeatRate.
func (m *beatModel) beats(mono []float32) (Grid, error) {
	mel, frames := Mel(mono)
	if frames == 0 {
		return Grid{}, errors.New("automix: nothing to analyse")
	}
	cs := chunks(mel, frames)
	beat := make([][]float32, len(cs))
	down := make([][]float32, len(cs))
	for i, c := range cs {
		out, err := m.s.Run([]string{"input_spectrogram"},
			[]onnx.Tensor{{Shape: []int64{1, int64(c.frames), melBands}, Data: c.data}},
			[]string{"beat", "downbeat"})
		if err != nil {
			return Grid{}, err
		}
		if len(out[0].Data) != c.frames || len(out[1].Data) != c.frames {
			return Grid{}, fmt.Errorf("automix: the model gave %d frames for %d", len(out[0].Data), c.frames)
		}
		beat[i], down[i] = out[0].Data, out[1].Data
	}
	b, d := stitch(cs, beat, down, frames)
	return gridOf(b, d), nil
}
