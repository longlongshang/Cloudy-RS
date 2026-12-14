package app

import (
	"math"
	"testing"
)

// The sheet keeps feeding through a short shot between two longer ones,
// without reversing, jumping at the cut or moving in reduced motion.
func TestScenePaperTravel(t *testing.T) {
	sec := sceneSection{end: 10, shots: []*sceneShot{{at: 0, bridge: true}, {at: 2}, {at: 2.05}, {at: 5}}}
	sec.finish()
	g := sceneG{plan: &scenePlan{secs: []sceneSection{sec}}}
	at := func(sec float64) float64 { g.t = sec; return g.paperTime(0) }
	for _, amp := range []float64{0.65, 1, 1.35} {
		g.plan.amp = amp
		prev := at(0)
		for i := 1; i <= 10000; i++ {
			now := at(float64(i) / 1000)
			if now <= prev || now-prev > 0.003 {
				t.Fatalf("at %d ms, intensity %g: paper moved from %g to %g", i, amp, prev, now)
			}
			prev = now
		}
		for _, cut := range []float64{2, 2.05, 5} {
			if math.Abs(at(cut)-amp*cut) > 1e-6 {
				t.Fatalf("paper out of step at %g, intensity %g", cut, amp)
			}
		}
	}
	g.still = true
	if at(1) != at(4) {
		t.Fatal("paper moved in reduced motion")
	}
}
