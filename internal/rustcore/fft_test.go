package rustcore

import (
	"fmt"
	"math"
	"math/cmplx"
	"slices"
	"testing"
)

func signal(n int) []complex128 {
	v := make([]complex128, n)
	for i := range v {
		v[i] = complex(math.Sin(float64(i)*0.122), math.Cos(float64(i)*0.39))
	}
	return v
}

// Mixed concurrent decoder sizes must preserve phase, amplitude and bin order.
func TestForwardMatchesGo(t *testing.T) {
	for _, n := range []int{1024, 4096, 1024, 4096, 64} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			x := signal(n)
			want := slices.Clone(x)
			fftGo(want)
			if Active() && n != 64 {
				if !transform(x) {
					t.Fatal("Rust declined a supported transform")
				}
			} else {
				FFT(x)
			}
			for i := range x {
				if diff := cmplx.Abs(x[i] - want[i]); math.IsNaN(diff) || diff > 1e-8 {
					t.Fatalf("bin %d: got %v want %v (difference %g)", i, x[i], want[i], diff)
				}
			}
		})
	}
}

// Include the Go to Rust call and reset both implementations with identical samples.
func BenchmarkSpectrumFFT(b *testing.B) {
	if !Active() {
		b.Skip("requires cloudy_core.dll")
	}
	for _, n := range []int{1024, 4096} {
		src := signal(n)
		for _, test := range []struct {
			name string
			run  func([]complex128)
		}{{"Go", fftGo}, {"Rust", FFT}} {
			b.Run(fmt.Sprintf("%d/%s", n, test.name), func(b *testing.B) {
				data := make([]complex128, n)
				b.ReportAllocs()
				for b.Loop() {
					copy(data, src)
					test.run(data)
				}
			})
		}
	}
}
