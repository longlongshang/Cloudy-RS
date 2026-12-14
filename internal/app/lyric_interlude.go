package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
)

// Through a long break in the singing, its intro or an interlude, the Now
// Playing lyrics hold three dots where the next line will come, lighting
// one after another and full as it begins, when they close up and give it
// their place (#428). The stage has its own (interlude): the breaks are the
// same.

const (
	interludeLeast  = 4 * time.Second // the shortest break the dots show in
	interludeAfter  = time.Second     // after the line before ends, they come
	interludeGap    = 6               // the gap between the lines (timedLines)
	interludeBreath = 1300 * time.Millisecond
)

// interludeKey keys the dots among the lines, by the line they come before.
type interludeKey int

// lyricDots are the dots the lyrics hold, kept as they close up.
type lyricDots struct {
	shown    bool // built: showing, or closing up
	fresh    bool // first built this frame: they open from nothing
	next     int  // the line they come before
	from, to time.Duration
	// space is the room they took in the lines as built last, with the gap
	// after them: the line they give way to moves up by as much.
	space float32
}

// interludeAfterLine returns the break after line cur, -1 for before the
// first, as the line it comes before and when the dots show through it,
// or next -1 for no break long enough.
func interludeAfterLine(lines []lyrics.Line, cur int) (next int, from, to time.Duration) {
	if len(lines) == 0 {
		return -1, 0, 0
	}
	if cur < 0 {
		if lines[0].At >= interludeLeast {
			return 0, 0, lines[0].At
		}
		return -1, 0, 0
	}
	if cur+1 >= len(lines) {
		return -1, 0, 0
	}
	end := max(lines[cur].End, lines[cur].At)
	if to := lines[cur+1].At; to-end > interludeLeast {
		return cur + 1, end + interludeAfter, to
	}
	return -1, 0, 0
}

// interludeDot is how wide each dot is, by the lines' type.
func interludeDot(st linesStyle) float32 {
	return min(18, max(10, st.size*0.48))
}

// interludeHeight is the height the dots take among the lines, open.
func interludeHeight(st linesStyle) float32 {
	return interludeDot(st) + 28
}

// interludeLit is how far dot i is lit, 0 to 1, progress through the break.
func interludeLit(progress float32, i int) float32 {
	return clamp01(progress*3 - float32(i))
}

// interludeDots builds the dots before line d.next, open while on and
// closing up after. The caller places them after handling row drags.
func (a *app) interludeDots(c *ui.Context, d *lyricDots, on bool, pos time.Duration, st linesStyle) ui.Element {
	dot, full := interludeDot(st), interludeHeight(st)
	fresh := d.fresh
	row := ui.Box(c.Key(interludeKey(d.next))).PassThrough()
	target := float32(0)
	if on && !d.fresh {
		target = 1
	}
	open := target
	switch a.motion {
	case motionLite:
		open = row.AnimateTo("open", target, ui.Animation{Duration: 220 * time.Millisecond, Ease: motionEase})
	case motionFull:
		open = row.AnimateTo("open", target, ui.Animation{Duration: 420 * time.Millisecond, Ease: motionEase})
	}
	if d.fresh {
		d.fresh = false
		c.AnimationFrame()
	}
	if !on && open < 0.01 {
		d.shown = false
	}
	// Their room grows from nothing, the gap after them with it: none
	// left as they go, the line after them does not jump.
	space := open * (full + interludeGap)
	row.Height(max(0, space-interludeGap)).Margin(min(0, space-interludeGap), 0, 0, 0)
	d.space = space
	if st.center {
		row.TransformOrigin(0.5, 0.5)
	} else {
		row.TransformOrigin(0, 0.5)
	}

	playing := a.pl.Playing()
	progress := float32(1)
	if span := d.to - d.from; span > 0 {
		progress = clamp01(float32((pos - d.from).Seconds() / span.Seconds()))
	}
	// The next third begins: the dot it lights heads for full.
	if on && playing && progress < 1 {
		third := (d.to - d.from) / 3
		at := d.from + time.Duration(min(2, int(progress*3))+1)*third
		c.After(at - pos + 20*time.Millisecond)
	}
	breath := float32(1)
	if a.motion == motionFull && on && playing && !fresh {
		// They breathe, all together, a half breath at a time.
		phase := time.Duration(c.Now().UnixMilli()) * time.Millisecond / interludeBreath
		if phase%2 == 0 {
			breath = 1.12
		} else {
			breath = 0.94
		}
		c.After(interludeBreath - time.Duration(c.Now().UnixMilli())*time.Millisecond%interludeBreath + 10*time.Millisecond)
	}
	fade := open
	if st.quiet {
		// Under a hot comment, with the lines.
		fade *= quietFaded
	}
	justify := ui.Start
	if st.center {
		justify = ui.Center
	}
	row.Children(func() {
		dots := ui.Row(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(justify).
			Padding(0, 12).Gap(dot*0.9).PassThrough().Opacity(fade).Scale(0.6+0.4*open, 0.6+0.4*open)
		dots.Children(func() {
			for i := range 3 {
				lit := interludeLit(progress, i)
				anim := ui.Animation{Duration: 150 * time.Millisecond}
				switch {
				case a.motion == motionOff:
					// Still: each lights as its third begins.
					lit = 0
					if progress*3 >= float32(i) && on {
						lit = 1
					}
					anim = ui.Animation{Duration: time.Millisecond}
				case fresh:
					// They open lit as far as the break has come.
					anim = ui.Animation{Duration: time.Millisecond}
				case on && playing && lit > 0 && lit < 1:
					// Lighting through its third, at the song's pace.
					third := (d.to - d.from) / 3
					end := d.from + time.Duration(i+1)*third
					lit, anim = 1, ui.Animation{Duration: max(time.Millisecond, end-pos), Ease: ui.Linear}
				}
				alpha := 0.28 + 0.72*lit
				ui.Box(c.Key(i)).Size(dot, dot).TransformOrigin(0.5, 0.5).
					AnimatePose(ui.Pose{Scale: breath}, ui.Animation{Duration: interludeBreath, Ease: ui.EaseInOut}).
					Children(func() {
						ui.Box(c).Size(dot, dot).Radius(999).Background(white).
							AnimatePose(ui.Pose{Fade: 1 - alpha}, anim)
					})
			}
		})
	})
	return row
}
