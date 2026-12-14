package app

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
)

var white = ui.RGB(255, 255, 255)

// npSettle is how long Now Playing takes to come or go, its spring at rest.
const npSettle = 640 * time.Millisecond

// npTextStart is when the playback controls and lyrics begin to appear.
const npTextStart = 0.45

// npPageBackground fades out what the transparent view still shows through
// before the page is unmounted, and fades it back after it is built again.
func npPageBackground(progress float32) float32 {
	return 1 - easeRange(progress, 0.52, 1)
}

// How Now Playing opens and closes. They end at rest rather than settling as
// a spring does, for what flies to land with nothing left of its speed, and
// closing starts gently, or it would cross the handover in a couple of frames.
var (
	npOpening = ui.Animation{Duration: 580 * time.Millisecond, Ease: ui.CubicBezier(0.32, 0.72, 0, 1)}
	npClosing = ui.Animation{Duration: 500 * time.Millisecond, Ease: ui.CubicBezier(0.42, 0, 0.12, 1)}
)

// npState tracks Now Playing opening and closing, and reports whether it is
// open and whether it has come to rest, open or closed. Call it once a
// build, before the window's content.
func (a *app) npState(c *ui.Context) (open, settled bool) {
	open = a.nowPlaying && a.pl.Current() != nil
	now := c.Now()
	if open != a.npOpen {
		a.npOpen, a.npChangedAt = open, now
		// The window buttons light over its dark backdrop, and as the
		// theme over the pages (Windows).
		if a.win != nil {
			buttons := mygo.ThemeSystem
			if open {
				buttons = mygo.ThemeDark
			}
			a.win.SetWindowButtonsTheme(buttons)
		}
	}
	remaining := npSettle - now.Sub(a.npChangedAt)
	if remaining > 0 {
		// Each build must ask again. Another redraw during the transition
		// can replace the previous timer before the backdrop is released.
		c.After(remaining)
	}
	return open, remaining <= 0
}

// npProgress is shared by the playback view and the page beneath it, so
// their handover stays in sync even if the animation reverses midway.
func (a *app) npProgress(root ui.Element, open bool) float32 {
	to, move := float32(0), npClosing
	if open {
		to, move = 1, npOpening
	}
	if a.motion == motionOff || a.pl.Current() == nil {
		return to
	}
	return clamp01(root.AnimateTo("now-playing", to, move))
}

// nowPlayingLayer holds Now Playing over the whole window, growing out of
// the player bar as it opens and folding back into it as it closes: the
// bar's shape opens up to the window, showing the view through it, the view
// staying put where it is at full size, so that nothing in it stretches.
func (a *app) nowPlayingLayer(c *ui.Context, open, settled bool) {
	w, h := c.Size()
	// The player measures the analysis only while its pane shows.
	player.SetAnalyzing(open && a.npPane == paneAnalysis)
	if !open || a.npPane != paneAnalysis {
		// Shown again, its sleeve is there already, not coming in.
		a.an.sleeveTrack = 0
	}
	k := a.npK
	dim := 0.4 * k
	if a.settings.GlobalGlass {
		dim *= npPageBackground(k)
	}
	if dim > 0.001 {
		ui.Box(c.Key("now-playing-dim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().
			Background(ui.RGB(0, 0, 0)).Opacity(dim)
	}
	layer := ui.Box(c.Key("now-playing-layer")).Absolute()
	if !open && settled || a.pl.Current() == nil {
		// Closed: nothing to paint or click.
		if a.backdropCache.canvas != nil || a.backdropCache.before != nil {
			a.releaseSoon()
		}
		a.backdropCache = backdropCache{}
		layer.Top(0).Left(0).Right(0).Bottom(0).Invisible()
		a.queueAt, a.wallState.track, a.wallState.find = -1, 0, wallFind{}
		a.npK = 0
		return
	}
	if !open {
		// On its way out, the window under it takes the clicks.
		layer.PassThrough()
	}
	from := a.barBox
	if from.W <= 0 {
		from = ui.Rect{Y: h - playerBarHeight, W: w, H: playerBarHeight}
	}
	r := lerpRect(from, ui.Rect{W: w, H: h}, k)
	layer.Left(r.X).Top(r.Y).Width(r.W).Height(r.H)
	if k < 1 {
		layer.Clip()
	}
	layer.Children(func() {
		full := ui.Box(c.Key("now-playing-full")).Absolute().Left(-r.X).Top(-r.Y).Size(w, h)
		if k < 1 {
			full.Effect(nowPlayingReveal{rect: r, radius: from.H / 2 * (1 - k)})
		}
		full.Children(func() {
			a.nowPlayingView(c)
			// Over the view, not in it: they don't fade with it, for what they
			// take over from in the bar has left.
			a.flights(c, a.pl.Current(), k)
		})
	})
}

// Round the composite in one draw. Clipping the subtree itself makes each
// transformed child share a changing clip mask the size of the reveal.
// The composite has the window's fixed size throughout the transition.
type nowPlayingReveal struct {
	rect   ui.Rect
	radius float32
}

func (nowPlayingReveal) EffectMargin() ui.Point { return ui.Point{} }

func (r nowPlayingReveal) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	scale := p.Scale()
	src := ui.Rect{X: inset.X, Y: inset.Y, W: box.W * scale, H: box.H * scale}
	p.Clip(r.rect, r.radius, func() { p.ImageRegion(content, src, box, ui.ImageOptions{}) })
}

// nowPlayingView fills the window with what plays: its cover over a slow
// drift of its own colors, the controls, and lyrics that follow the song.
func (a *app) nowPlayingView(c *ui.Context) {
	pl := a.pl
	tr := pl.Current()
	w, h := c.Size()
	art := a.art.get(netease.Sized(tr.Album.PicURL, 600), true)
	shown := a.npArt
	tint := ui.RGB(120, 120, 130)
	if shown != nil && !shown.failed {
		tint = shown.tint
	}
	accent := tint.Mix(white, 0.45)
	a.glowColor = tint.Mix(white, 0.75)
	a.npScrub.lamp = a.settings.NpLight

	root := ui.Box(c.Key("now-playing")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
		Background(ui.Hex("#0b0b0d")).TextColor(white)
	artOpacity := float32(1)
	if a.settings.GlobalGlass && c.Vibrancy() {
		root.Background(ui.Transparent)
		artOpacity = 0.53
	}
	// The pointer is over the view whenever it is in the window.
	pointerIn := root.Hovered()
	a.npPointer = pointerIn
	calm := a.npCalmness(c, root, pointerIn)
	// The tabs and the buttons over the view show with the pointer in it,
	// unless it has been still a while.
	// A menu open from it (律动效果, the song's menu) takes the pointer out
	// of the view, over it: the controls stay while it is open, the one
	// it came from among them.
	controls := (pointerIn || a.menu.open) && !a.more.npCalm.calm
	k := a.npK
	if k < 1 {
		// The view comes in through the bar's glass, and what is on it later,
		// once there is room for it.
		root.Opacity(easeRange(k, 0, 0.3))
	}
	if !commentable(tr) {
		a.npComments = false
	}
	a.npDrawer = root.AnimateTo("comments", b2f(a.npCommentsOut()), npDrawerMove)
	root.Children(func() {
		// 换景 draws a set of its own over the whole view.
		if lines, _ := a.shownLyrics(); a.sceneOn(lines) {
			a.sceneStage(c, tr, art, shown, accent)
		} else {
			a.backdrop(c, shown, tint, artOpacity)
		}

		// Over the backdrop, which is positioned too: positioned elements
		// paint over those in the flow.
		body := ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() { a.nowPlayingBody(c, tr, art, accent, w, h, controls, calm) })
		if k < 1 {
			body.Opacity(easeRange(k, npTextStart, 0.95))
		}
		a.commentDrawer(c, tr, w)
		a.npCalmCover(c)
	})
}

func (a *app) nowPlayingBody(c *ui.Context, tr *netease.Track, art *artwork, accent ui.Color, w, h float32, pointerIn bool, calm float32) {
	a.commentsFor(tr)
	a.npSpot = flightSpot{radius: 14, track: white.Alpha(0.18), fill: white.Alpha(0.9), smoke: accent.Mix(white, 0.35)}
	// An episode has what it is about and its captions in place of lyrics;
	// a song, lyrics in place of those.
	switch program := tr.ProgramID != 0; {
	case program && (a.npPane == paneWall || a.npPane == paneWiki || a.npPane == paneAnalysis):
		a.npPane = paneQueue
	case program && (a.npPane == paneLyrics || a.npPane == paneStage):
		a.npPane = paneProgram
		if a.captionsOn() {
			a.npPane = paneCaptions
		}
	case program && a.npPane == paneCaptions && !a.captionsShown():
		a.npPane = paneProgram
	case !program && (a.npPane == paneProgram || a.npPane == paneCaptions):
		a.npPane = a.lyricsPaneChosen()
	case a.npPane == paneWiki && !wikiShown(tr):
		a.npPane = a.lyricsPaneChosen()
	case a.npPane == paneComments:
		// The comments are a drawer now, not a pane.
		a.npPane, a.npComments = paneLyrics, true
	}
	if a.npPane != paneQueue {
		a.queueAt = -1
	}
	if a.npPane != paneWall {
		a.wallState.track, a.wallState.find = 0, wallFind{}
	}
	{
		// The top strip drags the window; the chevron closes the view,
		// showing only while the pointer is in the window, as the pane tabs do.
		// In full screen there is no window to drag.
		strip := ui.Row(c).Height(topBar(c)).Justify(ui.Center).AlignItems(ui.Center)
		if !a.npFull {
			strip.DragWindow()
		}
		strip.Children(func() {
			reveal(ui.Box(c.Key("close-reveal")), pointerIn).Children(func() {
				if iconButton(c.Key("close"), iconDown, 22, white.Alpha(0.7), "关闭").Clicked() {
					a.nowPlaying = false
				}
			})
		})
		a.fullScreenButton(c, pointerIn)
		if a.npPane == paneStage {
			// The stage takes the whole view: the lyrics are the show, the
			// controls a slim bar at the foot.
			// Calm, all but the lyrics and the progress fade away, as on
			// the lyrics.
			tabs := npTabsRow(c, w)
			npFade(reveal(tabs, pointerIn), npCalmFade(calm)).Children(func() {
				a.paneTabs(c, tabs)
				a.stageStyleButton(c)
			})
			a.stage(c, tr, accent)
			a.stageBar(c, tr, art, accent, calm)
			return
		}
		if a.npPane == paneAnalysis {
			// The analysis takes the whole view too.
			tabs := npTabsRow(c, w)
			npFade(reveal(tabs, pointerIn), npCalmFade(calm)).Children(func() { a.paneTabs(c, tabs) })
			a.analysisPane(c, tr, art, accent, w, h, pointerIn, calm)
			return
		}
		if a.npPane == paneWall {
			// The wall takes the whole view too, under the song playing.
			a.wallPane(c, tr, art, accent, w, h, pointerIn)
			return
		}
		if a.npPortraitView(w, h) {
			// Tall, the cover and the controls go over the lyrics (#74).
			tabs := npTabsRow(c, w)
			npFade(reveal(tabs, pointerIn), npCalmFade(calm)).Children(func() { a.paneTabs(c, tabs) })
			a.npPortrait(c, tr, art, accent, w, h, calm)
			return
		}

		// The cover's column is laid out for two moments, awake and calm,
		// and goes between the two as Now Playing calms, everything in it
		// moving on one curve: its width holds what both need, for the
		// lyrics beside it not to wrap anew as it goes. Awake, the cover is
		// as large as the room the tabs over it and what goes under it
		// leave; calm, what folds up and the tabs are gone, and it grows
		// into their room. Too short for a cover over the title (under
		// npCardCover), it goes beside it, small, as the mini window's card
		// has it, and from there grows over it as the view calms.
		cs := &a.more.npCalm
		infoH, under := cs.infoH, cs.under
		if infoH <= 0 {
			infoH = 52
		}
		if under <= 0 {
			under = npRestGuess - 80
		}
		bar := topBar(c)
		big := func(room, under float32) float32 {
			return min(npSideMax(w), room-npTitleGap-infoH-under)
		}
		coverA := big(h-bar-npRowFoot-2*(npTabsHeight+npTabsGap), under)
		coverC := coverA
		if a.settings.NpCalm {
			coverC = max(coverA, big(h-bar-npCalmFoot, under-cs.foldedTotal()))
		}
		// With some slack, for a window resized about the threshold not to
		// go between the two at every step.
		card := func(cover float32, was bool) bool {
			if was {
				return cover < npCardCover+npCardSlack
			}
			return cover < npCardCover
		}
		cardA, cardC := card(coverA, cs.cardA), card(coverC, cs.cardC)
		cs.cardA, cs.cardC = cardA, cardC
		cardS := max(72, min(112, (h-bar)*0.2))
		side := float32(npSideLeast)
		if !cardA {
			side = max(side, coverA)
		}
		if !cardC {
			side = max(side, coverC)
		}
		lay := npCalmLay(calm)
		// What is in the column is as wide as the cover as it is now, for the
		// progress and the controls to line up with it; the room the column
		// keeps past it, for the calm cover, stays empty.
		inner := float32(npSideLeast)
		switch {
		case cardA && !cardC:
			inner = max(inner, lerp(cardS, coverC, lay))
		case !cardA:
			inner = max(inner, lerp(coverA, coverC, lay))
		}
		// Narrow, the heart, comments and menu go under the artist: beside
		// the title they left it a few letters.
		// By the column awake, which calming does not change.
		stacked := cardA || max(npSideLeast, coverA) < npStackWidth
		// Calming, the controls first fade (npCalmFade), then the column
		// closes up and the cover grows, on one curve (npCalmLay).
		// Calm, the room under the column for the lyrics' tools is gone.
		foot := lerp(npRowFoot, npCalmFoot, lay)
		padX := npSideX(w)
		// The comments, out, come over the pane rather than take its room:
		// the lyrics keep the width, and the lines, they had without them
		// (the user, 2026-12-08: the drawer pushed them to the middle).
		a.more.npPaneW = w - 2*padX - side - npGapX(w)
		tabs := npTabsRow(c, w)
		npFade(reveal(tabs, pointerIn), npCalmFade(calm)).Children(func() { a.paneTabs(c, tabs) })
		row := ui.Row(c.Key("np-row")).Grow(1).Padding(0, padX, foot, padX).Gap(npGapX(w)).AlignItems(ui.Stretch)
		row.Children(func() {
			var coverTop float32
			var volume ui.Element
			col := ui.Column(c.Key("np-side")).Width(inner).Justify(ui.Center).Gap(0)
			col.Children(func() {
				coverTop = ui.Box(c.Key("cover-top")).Height(0).LayoutBounds().Y
				// A card going over to a cover over the title: how far.
				k := float32(0)
				if cardA && !cardC {
					k = lay
				}
				titleSize := float32(22)
				if cardA {
					titleSize = lerp(19, 22, k)
				}
				var infoEl ui.Element
				info := func() { a.npInfo(c, tr, titleSize) }
				actions := func(size float32) { a.npActions(c, tr, size) }
				switch {
				case cardA:
					// The card, and on the way to a cover over the title: the
					// cover and what plays placed by hand, each between where
					// the card has it and where the cover over the title would.
					cover := lerp(cardS, coverC, k)
					if cardC {
						cover = cardS
					}
					cardH := max(cardS, infoH)
					// Room for what plays under the cover is made by the time it
					// fades in there, halfway.
					blockH := max(cardH, cover+(npTitleGap+infoH)*clamp01(k*2))
					ui.Box(c.Key("np-card")).Width(inner).Height(blockH).Children(func() {
						ui.Box(c.Key("np-card-cover")).Absolute().Left(0).Top(lerp((cardH-cardS)/2, 0, k)).Children(func() {
							a.npCover(c, tr, art, cover)
						})
						// What plays cannot slide across the cover growing under
						// it: it fades out beside the cover, and in under it.
						infoEl = ui.Column(c.Key("np-info")).Absolute().Gap(4)
						if k < 0.5 {
							infoEl.Left(cover + 16).Top((max(cover, infoH) - infoH) / 2).Width(max(40, inner-cover-16)).Opacity(1 - k*2)
						} else {
							infoEl.Left(0).Top(cover + npTitleGap).Width(inner).Opacity(k*2 - 1)
						}
						infoEl.Children(info)
					})
				default:
					a.npCover(c, tr, art, lerp(coverA, coverC, lay))
					if stacked {
						infoEl = ui.Column(c.Key("np-info")).Margin(npTitleGap, 0, 0, 0).Gap(4).Children(info)
					}
				}
				if stacked {
					gap := float32(6)
					if cardA {
						gap = lerp(14, 6, k)
					}
					// The heart and the comments at the left, the menu at the
					// right, as under a song in a list. Calm, they fold up.
					a.npFold(c, "np-actions", calm, func() {
						ui.Row(c.Key("np-actions")).Padding(gap, 0, 10, 0).Margin(0, -6, 0, -6).Gap(14).AlignItems(ui.Center).Children(func() {
							actions(20)
							ui.Spacer(c)
							a.songMenu(c.Key("more"), tr, 20, white.Alpha(0.7))
						})
					})
					// Folded, what plays keeps some room under it.
					ui.Box(c).Height(10 * lay)
				} else {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Margin(npTitleGap+8, 0, 18, 0).Children(func() {
						infoEl = ui.Column(c.Key("np-info")).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(info)
						npFade(ui.Row(c.Key("np-actions")).Gap(8).AlignItems(ui.Center), npCalmFade(calm)).Children(func() {
							actions(22)
							a.songMenu(c.Key("more"), tr, 22, white.Alpha(0.7)).Margin(0, -8, 0, 0)
						})
					})
				}
				volume = a.npControls(c, tr, accent, calm)
				// How tall what is under the cover came out, for the cover's
				// size in the next frame.
				// How tall what plays and what goes under it came out awake,
				// for the cover's sizes in the next frame.
				end := ui.Box(c.Key("np-end")).Height(0).LayoutBounds().Y
				if ib, cv := infoEl.LayoutBounds(), a.npSpot.cover; calm == 0 && ib.H > 0 && cv.H > 0 && end > 0 {
					got := end - max(ib.Y+ib.H, cv.Y+cv.H)
					if math.Abs(float64(ib.H-cs.infoH)) > 0.5 || math.Abs(float64(got-cs.under)) > 0.5 {
						cs.infoH, cs.under = ib.H, got
						c.AnimationFrame()
					}
				}
			})
			// The rest of the column's room, for the lyrics to stay put.
			ui.Box(c.Key("np-side-room")).Width(side-inner).Margin(0, -npGapX(w), 0, 0)
			tools := lyricToolsNone

			pane := ui.Column(c.Key("pane")).Grow(1).Basis(0).MinWidth(0)
			pane.Children(func() {
				// The pane starts level with the cover beside it, but below the
				// tabs, which start level with the pane's top: they come and go
				// with the pointer, so they sit out of the flow, never over it.
				b := pane.LayoutBounds()
				// It stays put as the view calms: the lyrics would slide.
				switch {
				case b.H <= 0 || coverTop <= 0:
					c.AnimationFrame() // not laid out yet: the next frame places it
				case calm == 0:
					if top := max(coverTop-b.Y, npTabsHeight+8); top != a.npPaneTop {
						a.npPaneTop = top
						c.AnimationFrame()
					}
				}
				// Calm, it keeps where it was and asks for nothing: it asked
				// for a frame each frame, at the display's rate for as long as
				// the view was calm, and every glass over it blurred anew.
				// Eased: going over to the card or back moves the cover's top,
				// which the lyrics would follow in one jump.
				ui.Box(c).Height(pane.AnimateTo("pane-top", a.npPaneTop, ui.Animation{Duration: 300 * time.Millisecond, Ease: motionEase}))
				tools = a.npPaneBody(c, tr, h)
			})
			// The lyrics' tools go under the volume, in the room the column
			// leaves at its foot: out of its flow, which moves nothing in it.
			if tools != lyricToolsNone && calm < 0.5 {
				r, s, v := row.LayoutBounds(), col.LayoutBounds(), volume.LayoutBounds()
				if v.H == 0 {
					c.AnimationFrame() // not laid out yet: the next frame places them
					return
				}
				a.lyricTools(c, tr.ID, ui.Rect{X: s.X - r.X, Y: v.Y + v.H - r.Y + 12, W: s.W}, tools)
			}
		})
	}
}

// Now Playing grows with its window rather than keeping to a column in the
// middle of it: in a wide window the room beside the cover's column, the
// gap after it, the cover and the lyrics' type all grow, so that the
// lyrics, still set from the left, take the width rather than leaving its
// right empty. Past npMaxWidth the two keep together in the middle.

// npMaxWidth is how wide the cover's column and the pane beside it go, at
// most.
const npMaxWidth = 1680

// npSideX is how far in from the sides of a view w wide the cover's column
// and the pane are: a share of the width, at least 72.
func npSideX(w float32) float32 {
	return max(72, w*0.075, (w-npMaxWidth)/2)
}

// npGapX is the room between the cover's column and the pane.
func npGapX(w float32) float32 {
	return max(64, min(136, w*0.055))
}

// npSideMax is how large the cover goes in a view w wide, room allowing.
func npSideMax(w float32) float32 {
	return min(w*0.34, 540)
}

// npLyricGrow is how much larger than at its usual size the lyrics are set
// in a pane paneW wide: none up to 640, at most a quarter more.
func npLyricGrow(paneW float32) float32 {
	return max(1, min(1.25, 1+(paneW-640)/1600))
}

// npLyricEdge is how far from the lyrics pane's top and foot their lines
// fade out.
const npLyricEdge = 72

// npTabsHeight is how tall the row of Now Playing's tabs is, for what is
// under it to start below it.
const npTabsHeight = 28

const (
	npTabsGap = 16 // between the tabs and the cover under them, at least
	npRowFoot = 44 // under the cover's column, for the lyrics' tools
	// npCalmFoot is kept under the column calm: with none, a wide window
	// at its least height grew the cover until the progress touched its
	// foot, half out of sight (the user, 1.3.3-test.1).
	npCalmFoot   = 28
	npRestGuess  = 270 // what goes under the cover, before it is laid out
	npCoverLeast = 96  // the cover's least size, in the shortest window
	npSideLeast  = 280 // how narrow the cover's column goes
	// npStackWidth is the column's width under which the heart, comments
	// and menu go under the title rather than beside it.
	npStackWidth = 380
	// npCardCover is how large the cover must come out over the title;
	// smaller, it goes beside it (the card).
	npCardCover = 150
	npCardSlack = 16 // how much larger it must be to leave the card
	npTitleGap  = 28 // between the cover and the title under it
)

// npPaneBody fills Now Playing's pane with the one chosen, and says which of
// the lyrics' tools it has use for.
func (a *app) npPaneBody(c *ui.Context, tr *netease.Track, h float32) lyricToolSet {
	switch a.npPane {
	case paneLyrics:
		return a.lyricsPane(c, tr, h)
	case paneComments:
		a.commentsPane(c, a.commentsFor(tr))
	case paneWiki:
		a.wikiPane(c, tr)
	case paneProgram:
		a.programPane(c, tr)
	case paneCaptions:
		a.captionsPane(c, tr, h)
	default:
		a.queuePane(c)
	}
	return lyricToolsNone
}

// npInfo is what plays, under or beside the cover: the title, and the
// singers under it.
func (a *app) npInfo(c *ui.Context, tr *netease.Track, titleSize float32) {
	if r := a.pl.Radio(); r != "" {
		a.radioChip(c, r)
	}
	_, title := a.marqueeLine(c, "np-title", tr.Name, titleSize, 700, -0.3)
	a.npSpot.title = title.LayoutBounds()
	// Match fly-title's grayscale glyph coverage so landing on Windows
	// does not snap from grayscale AA to ClearType RGB subpixel fringes
	// after the opening motion finishes.
	title.Translate(-1e-4, 0)
	if a.npTitleFlying() {
		title.Opacity(0)
	}
	if !tr.Explicit() {
		a.artistLinks(c, tr, white.Alpha(0.6), white, true).FontSize(15).SingleLine()
		return
	}
	// Its E before the singers (#87), not by the title, which flies.
	ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
		explicitBadge(c, white.Alpha(0.6), ui.RGB(28, 28, 32), 14)
		a.artistLinks(c, tr, white.Alpha(0.6), white, true).FontSize(15).SingleLine().Shrink(1).MinWidth(0)
	})
}

// npActions are the heart, the comments, in a room the two listening, and
// 添加到歌单, by what plays.
func (a *app) npActions(c *ui.Context, tr *netease.Track, size float32) {
	a.likeCountButton(c.Key("like"), tr, size, white.Alpha(0.7))
	a.commentCountButton(c.Key("comment-count"), tr, size, white.Alpha(0.7))
	if a.inTogether() {
		// In a room, the two: what opens it (the song menu's row
		// does too).
		a.togetherAvatars(c.Key("together"), size, white, ui.RGB(40, 36, 46))
	}
	a.npAddButton(c, tr, size, white.Alpha(0.7))
}

// npControls are the progress, the times by it, play and the volume, under
// what plays; calm, all but the progress fold up. It returns the volume's
// row, which the lyrics' tools go under.
func (a *app) npControls(c *ui.Context, tr *netease.Track, accent ui.Color, calm float32) ui.Element {
	pl := a.pl
	var volume ui.Element
	scrub := a.scrubber(c.Key("np-scrub"), &a.npScrub, white.Alpha(0.18), white.Alpha(0.9), 16, accent.Mix(white, 0.35))
	a.npSpot.scrub = scrub.LayoutBounds()
	a.flown(scrub)
	// As tall with the quality's badge as without it: the badge goes
	// while the next song loads, and the column would move with it.
	a.npFold(c, "np-times", calm, func() {
		ui.Row(c).Height(16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, clock(pl.Position())).FontSize(11).FontFeatures("tnum").TextColor(white.Alpha(0.5))
			ui.Spacer(c)
			if tr.ProgramID != 0 {
				// An episode's speed, where a song shows its quality.
				a.speedButton(c)
			} else {
				a.qualityBadge(c)
			}
			ui.Spacer(c)
			status := "-" + clock(pl.Duration()-pl.Position())
			if pl.Loading() {
				status = "正在缓冲…"
			}
			ui.Text(c, status).FontSize(11).FontFeatures("tnum").TextColor(white.Alpha(0.5))
		})
	})
	// Calm, the controls fold up, play too: what plays is all
	// there is to see.
	a.npFold(c, "np-transport", calm, func() {
		ui.Box(c).Padding(14, 0, 18, 0).Children(func() {
			a.playFlies = a.flown
			a.transport(c, white, white.Alpha(0.45), accent, 28)
			a.playFlies = nil
			a.npSpot.play = a.playSpot
		})
	})
	a.npFold(c, "np-volume", calm, func() {
		volume = ui.Row(c.Key("np-volume-row")).Justify(ui.Center).Children(func() {
			a.npVolume(c, 28, white.Alpha(0.7), white.Alpha(0.18), white.Alpha(0.5))
		})
	})
	return volume
}

// npTabsRow is the row of Now Playing's tabs, in the same place for every
// pane, so that they stay put going from one to another: at the top, level
// with the cover's left. They start from the left, so that only the last,
// the comments, moves as its count changes.
func npTabsRow(c *ui.Context, w float32) ui.Element {
	return ui.Row(c.Key("tabs")).Absolute().Top(topBar(c)).Left(npSideX(w)).Height(npTabsHeight).Gap(6).AlignItems(ui.Center)
}

// reveal fades e in while the pointer is in the window, and out when it
// leaves.
func reveal(e ui.Element, shown bool) ui.Element {
	pose := ui.Pose{Fade: 1}
	if shown {
		pose = ui.Pose{}
	}
	return e.AnimatePose(pose, ui.Animation{Duration: 200 * time.Millisecond})
}

// lyricsPaneChosen is the pane of lyrics the listener chose last: what
// the app starts on, before the player is made. Now Playing shows an
// episode's in place of either.
func (a *app) lyricsPaneChosen() int {
	if a.settings.LyricsStage {
		return paneStage
	}
	return paneLyrics
}

// The panes of Now Playing.
const (
	paneLyrics = iota
	paneQueue
	paneStage
	paneComments
	paneProgram
	paneCaptions
	paneWall
	paneWiki
	paneAnalysis
)

// npTab is a tab of Now Playing: its pane, and what it says.
type npTab struct {
	pane  int
	label string
}

// npTabs returns the tabs of Now Playing, in order, for what plays: ⌘1
// chooses the first, ⌘2 the second, and on.
func (a *app) npTabs() []npTab {
	if tr := a.pl.Current(); tr != nil && tr.ProgramID != 0 {
		tabs := []npTab{{paneProgram, "简介"}}
		if a.captionsShown() {
			tabs = append(tabs, npTab{paneCaptions, "字幕"})
		}
		return append(tabs, npTab{paneQueue, "待播清单"})
	}
	// The comments have no tab: they come out from the right, in their
	// drawer, from the comments button (ui_comment_drawer.go).
	tabs := []npTab{{paneLyrics, "歌词"}, {paneStage, "律动"}, {paneAnalysis, "分析"}, {paneQueue, "待播清单"}, {paneWall, "选歌"}}
	if wikiShown(a.pl.Current()) {
		tabs = append(tabs, npTab{paneWiki, "百科"})
	}
	return tabs
}

// paneTabs fills row with the tabs of Now Playing, a pill sliding under them
// to the one chosen, which it finds laid out in the frame before.
func (a *app) paneTabs(c *ui.Context, row ui.Element) {
	move := ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.12}}
	x, w, h := row.AnimateTo("pill-x", a.npPill.X, move), row.AnimateTo("pill-w", a.npPill.W, move), a.npPill.H
	// Drawn on the row, under the tabs: over them, it would bend their words.
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		if w <= 0 {
			return
		}
		pill := ui.Rect{X: r.X + x, Y: r.Y + (r.H-h)/2, W: w, H: h}
		p.Fill(pill, white.Alpha(0.14), h/2)
	})
	for _, t := range a.npTabs() {
		label := t.label
		if t.pane == paneComments {
			label = a.commentsTab()
		}
		tab := a.paneTab(c, t.pane, label)
		if t.pane == a.npPane {
			b, r := tab.LayoutBounds(), row.LayoutBounds()
			if at := (ui.Rect{X: b.X - r.X, W: b.W, H: b.H}); at != a.npPill && b.W > 0 {
				a.npPill = at
				c.AnimationFrame()
			}
		}
	}
}

// choosePane shows pane i in Now Playing, remembering lyrics or the stage,
// whichever was chosen, for the next song.
func (a *app) choosePane(i int) {
	a.npPane = i
	if (i == paneLyrics || i == paneStage) && a.settings.LyricsStage != (i == paneStage) {
		a.settings.LyricsStage = i == paneStage
		a.settings.save()
	}
}

// radioChip says which radio plays, over the title: a click on it, or on
// its cross, leaves the radio, playing on the song.
func (a *app) radioChip(c *ui.Context, name string) {
	icon, exit := iconRadio, "退出私人 FM"
	switch {
	case name == heartRadio:
		icon, exit = iconHeartFill, "退出心动模式"
	case isRoam(name):
		exit = "退出风格漫游"
	}
	chip := ui.ButtonBase(c.Key("radio-chip")).Gap(5).Padding(3, 6, 3, 8).Margin(0, 0, 4, -8).Radius(999).
		AlignItems(ui.Center).AlignSelf(ui.Start).FocusRing(false).Label(exit).Tooltip(exit)
	bg, fg, cross := ui.Transparent, white.Alpha(0.6), float32(0.5)
	if chip.Hovered() {
		bg, fg, cross = white.Alpha(0.12), white.Alpha(0.85), 1
	}
	chip.Background(chip.AnimateColor("bg", bg, motionHover)).TextColor(fg)
	chip.Children(func() {
		ui.Icon(c, icon).Size(12, 12)
		ui.Text(c, radioLabel(name)).FontSize(11.5).FontWeight(700).LetterSpacing(0.3)
		ui.Icon(c, iconX).Size(11, 11).Opacity(cross)
	})
	if chip.Clicked() {
		a.exitRadio()
	}
}

// qualityTier is the quality a stream plays at, as the badge under the
// progress names it, and the badge's color: "" for one under lossless, or a
// lossless one not yet decoded far enough to tell. NetEase serves a better
// file than its level says: asked for Hi-Res, it answered "lossless" for
// every song of a listener's cache, a third of them 24-bit or 96 kHz, where
// its own lossless goes to 48 kHz/16-bit at most; and a FLAC of the
// listener's own is "lossless" by its name. So the file decides too: past
// 48 kHz or 16 bits, Hi-Res. 超清母带 only NetEase can say (1.4.1-test.11).
func qualityTier(st *netease.Stream, rate, bits int) (string, ui.Color) {
	if st == nil {
		return "", ui.Color{}
	}
	switch {
	case st.Level == "jymaster":
		return "超清母带", ui.Hex("#d8b4ff")
	case st.Level == "hires" || bits == 1:
		return "Hi-Res", ui.Hex("#ffb86b")
	case !netease.Lossless(st.Level) || rate <= 0:
		return "", ui.Color{}
	case bits >= 24 || rate > 48000:
		return "Hi-Res", ui.Hex("#ffb86b")
	}
	return "无损", ui.Hex("#f5d58a")
}

// qualityBadge marks a lossless stream, Hi-Res or 超清母带, as it plays. It
// is as tall as the row of times it sits in: taller, its top was cut off
// as the row folded open again after Now Playing calmed (1.4.1-test.10).
func (a *app) qualityBadge(c *ui.Context) {
	rate, bits := a.pl.SourceFormat()
	label, ink := qualityTier(a.pl.Stream(), rate, bits)
	if label == "" {
		return
	}
	ui.Box(c.Key("quality-badge")).Height(16).Padding(0, 6).Radius(4).Center().Border(1, ink.Alpha(0.55)).
		Label("音质：" + label).Children(func() {
		ui.Text(c, label).FontSize(9.5).FontWeight(800).LetterSpacing(0.6).TextColor(ink).SingleLine()
	})
}

// stageBar is the slim bar along the foot of the stage: what plays, where
// it is, and the controls.
func (a *app) stageBar(c *ui.Context, tr *netease.Track, art *artwork, accent ui.Color, calm float32) {
	a.tickTimes(c)
	pl := a.pl
	ui.Column(c).Padding(0, 48, 28, 48).Gap(10).Children(func() {
		a.scrubber(c.Key("stage-scrub"), &a.npScrub, white.Alpha(0.18), white.Alpha(0.9), 14, accent.Mix(white, 0.35))
		// Calm, what plays and the controls fade, the progress stays.
		npFade(ui.Row(c.Key("stage-controls")), npCalmFade(calm)).Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
				if bmp := bitmap(art); bmp != nil {
					cov := ui.Box(c.Key(tr.ID)).Size(44, 44).Label("律动封面")
					a.coverContext(cov, tr)
					in := artIn(cov, bmp)
					cov.Children(func() { artImage(c, bmp, 8, in) })
				}
				ui.Column(c).Shrink(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, tr.Name).FontSize(14).FontWeight(700).SingleLine()
					a.artistLinks(c, tr, white.Alpha(0.55), white).FontSize(12).SingleLine()
				})
				a.likeCountButton(c.Key("like"), tr, 17, white.Alpha(0.6))
				a.commentCountButton(c.Key("comment-count"), tr, 17, white.Alpha(0.6))
				a.npAddButton(c, tr, 17, white.Alpha(0.6))
				a.songMenu(c.Key("more"), tr, 17, white.Alpha(0.6)).Margin(0, 0, 0, -10)
			})
			a.transport(c, white, white.Alpha(0.45), white, 22)
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).Justify(ui.End).Children(func() {
				ui.Text(c, clock(pl.Position())+" / "+clock(pl.Duration())).FontSize(11.5).FontFeatures("tnum").TextColor(white.Alpha(0.5))
			})
		})
	})
}

func (a *app) paneTab(c *ui.Context, i int, label string) ui.Element {
	b := ui.ButtonBase(c.Key(i)).Padding(6, 14).Radius(999).FocusRing(false).Label(label)
	bg, fg := ui.Transparent, white.Alpha(0.55)
	if a.npPane == i {
		fg = white
	} else if b.Hovered() {
		bg = white.Alpha(0.06)
	}
	b.Background(b.AnimateColor("bg", bg, motionHover))
	b.Children(func() {
		if i != paneComments {
			ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(fg)
			return
		}
		// The count rolls as it changes, from one song's to the next.
		n, text := a.commentCount(), ""
		if n > 0 {
			text = " " + count(n)
		}
		ui.Text(c, "评论").FontSize(13).FontWeight(600).TextColor(fg)
		rollCount(c, &a.tabCount, n, text, fg)
	})
	if b.Clicked() {
		a.choosePane(i)
	}
	return b
}

// lyricsPane shows the lyrics of tr, and reports which of their tools to
// show with them.
func (a *app) lyricsPane(c *ui.Context, tr *netease.Track, h float32) lyricToolSet {
	pl := a.pl
	lines, loaded := a.shownLyrics()
	if len(lines) == 0 {
		col := ui.Column(c).Grow(1)
		if loaded {
			col.Center()
		}
		dim, _ := a.quietShown(c, col, tr, lines, loaded)
		quietUnder(col, dim)
		col.Children(func() {
			if !loaded {
				lyricsSkeleton(c, npShimmer(c))
				return
			}
			ui.Text(c, "纯音乐，请欣赏").FontSize(24).FontWeight(700).TextColor(white.Alpha(0.4))
		})
		a.quietCard(c, dim, h*0.18)
		// Nothing to size or time: the settings are at the top right.
		return lyricToolsNone
	}
	if lyrics.IsPlain(lines) {
		// Tall, the lyrics have the width of the view: centered in it.
		a.plainLyrics(c, "plain-lyrics", lines, 24*a.lyricScale(), a.more.npPortrait)
		return lyricToolsPlain
	}
	shift := a.lyricShift(tr.ID)
	pos := pl.Position() + shift
	cur := lyrics.Index(lines, pos)
	// Redraw as the next line begins.
	if pl.Playing() && cur+1 < len(lines) {
		c.After(lines[cur+1].At - pos + 20*time.Millisecond)
	}
	if a.lyricTrack != tr.ID {
		a.lyricTrack, a.lyricAt = tr.ID, -2
		a.lyricScroll, a.lyricGlide, a.lyricDots = ui.ScrollState{}, lyricGlide{}, lyricDots{}
	}
	beforeY := a.lyricScroll.Y
	lag := a.lyricGlide.step(c, &a.lyricScroll)

	scroll := ui.Scroll(c.Key("lyrics")).Grow(1).TrackScroll(&a.lyricScroll).Label("歌词列表")
	a.lyricFace(scroll)
	// Fade each row at the pane's edges without an extra bitmap layer
	// around the native word-by-word text.
	drum := a.settings.LyricPerspective && a.more.npPortrait
	st := linesStyle{size: 30 * a.lyricScale() * npLyricGrow(a.more.npPaneW), weight: 800, lineHeight: 1.25, shift: shift,
		edges: true, stagger: a.motion != motionOff, scrolled: a.lyricScroll.Y - beforeY,
		center: a.more.npPortrait && !a.settings.LyricPerspective}
	if a.motion != motionOff {
		st.bounce = clamp01(float32(a.settings.LyricBounce))
	}
	if a.settings.LyricPerspective {
		st.tilt = 2 * clamp01(float32(a.settings.LyricTilt))
	}
	if box := scroll.LayoutBounds(); st.tilt > 0 && box.H > 0 && drum {
		// Keep the upstream portrait drum beneath the cover.
		st.focusY = max(1, min(box.H, h-npPortraitFoot-box.Y)*npDrumFocus)
		st.arcY = box.Y + st.focusY + lag + a.lyricScroll.Y - beforeY
		st.drumR = npDrumRadius(st.size, st.tilt, st.focusY)
		st.center = true
		scroll.Padding(st.focusY, 8, max(h*0.5, box.H-st.focusY), 0)
	} else if box := scroll.LayoutBounds(); box.H > 0 {
		st.focusY = box.H * 0.38
		if st.tilt > 0 {
			// The sung line passes through the rightmost point of the arc.
			st.arcY = box.Y + st.focusY + lag + a.lyricScroll.Y - beforeY
			st.arcInset, st.arcRadius = min(125, box.W*0.17), box.H*0.82
			scroll.TransformOrigin(0, st.focusY/box.H).RotateY(-19 * st.tilt).Perspective(max(700, box.W*2.7))
		}
		scroll.Padding(st.focusY, 8+st.arcInset*st.tilt, max(h*0.5, box.H-st.focusY), 0)
	}
	// The perspective lyrics blur as they always did; the regular view
	// as the listener chose. Never to save power.
	st.blurLevel = clamp01(float32(a.settings.LyricBlurLevel))
	st.blur = (st.tilt > 0 || a.settings.LyricBlur) && !a.settings.PowerSaver && st.blurLevel > 0
	dim, quiet := a.quietShown(c, scroll, tr, lines, loaded)
	if dim > 0.98 {
		// Under the hot comment, gone, not drawn faint.
		scroll.Invisible()
	}
	defer a.quietCard(c, dim, h*0.18)
	st.quiet, st.dots = quiet, true
	a.timedLines(c, scroll, lines, pos, cur, lag, st, nil)
	return lyricToolsAll
}

// linesStyle is how timedLines sets its lines: the size, weight and
// leading of their type; quiet nearly hides them, under a hot comment.
type linesStyle struct {
	size       float32
	weight     int
	lineHeight float32
	focusY     float32 // active line's anchor in the pane, or 0 in the regular view
	blur       bool    // the lines other than the one sung are blurred
	blurLevel  float32 // how much, 0 to 1, 0.5 as designed
	edges      bool    // lines fade as they near the pane's top and foot
	// scrolled is how far the offset moved since the lines were laid out
	// last, which their bounds are of: the frame the glide jumps to the
	// next line, they show that much higher than they were laid out.
	scrolled  float32
	arcY      float32 // arc center in the previous layout's coordinates
	arcInset  float32 // horizontal room reserved for the arc's rightmost point
	arcRadius float32
	tilt      float32 // 1 preserves the original arc, 0 uses the flat layout
	center    bool    // the lines are centered in the pane, not set from the left
	drumR     float32 // the radius of the drum the lines go round, tall, or 0
	bounce    float32 // the strength of the automatic scroll's overshoot
	stagger   bool    // each row follows the spring a little after the one sung
	quiet     bool
	dots      bool          // three dots stand through a long break (#428)
	shift     time.Duration // how early they run, as a line clicked seeks
}

// lineEdge is how much of a line shows by the lyrics pane's top and foot,
// view: b is where it was laid out last, scrolled how far the offset has
// moved since, and lag how far the glide holds it back. The frame the glide
// jumps to the next line, the offset moves a line on and lag holds the lines
// back as far: they show where they were. Faded by where they were laid out,
// held back by lag alone, they faded as a line lower, and the line gone out
// at the top showed for that frame, a flash at the lyrics' top (#202).
func lineEdge(b, view ui.Rect, scrolled, lag float32) float32 {
	mid := b.Y + b.H/2 - scrolled - lag - view.Y
	return min(easeRange(mid, 0, npLyricEdge), easeRange(view.H-mid, 0, npLyricEdge))
}

// placeLine sets line where the lyrics show it, as laid out last in view
// and held back by rowLag. The column already carries lag, so each row
// translates only by the difference, including on the arc and drum.
func (a *app) placeLine(line ui.Element, st linesStyle, view ui.Rect, lag, rowLag float32) {
	x, y := float32(0), lag-rowLag
	edge := float32(1)
	if b := line.LayoutBounds(); st.edges && view.H > 0 && b.H > 0 {
		if edge = lineEdge(b, view, st.scrolled, rowLag); edge < 1 && st.drumR == 0 {
			line.Opacity(edge)
		}
	}
	if bounds := line.LayoutBounds(); st.arcRadius > 0 && bounds.H > 0 {
		// The left end follows a circle; the line turns gently
		// outward with its radius as the lyrics roll past.
		r := st.arcRadius
		dy := bounds.Y + bounds.H/2 - st.arcY + y
		dy = max(-0.8*r, min(0.8*r, dy))
		dx := float32(math.Sqrt(float64(r*r - dy*dy)))
		angle := float32(math.Atan2(float64(dy), float64(dx))) * (0.45 * 180 / math.Pi)
		line.Rotate(angle * st.tilt)
		x = max(0, st.arcInset-(r-dx)) * st.tilt
	}
	if bounds := line.LayoutBounds(); st.drumR > 0 && bounds.H > 0 {
		d := npDrumAt(bounds.Y+bounds.H/2-st.arcY+y, st.drumR)
		// Its light follows the drum frame by frame, not on the
		// fade's curve, which would lag behind it turning.
		y += d.shift
		line.Scale(d.scale, d.scale*d.squash).Opacity(d.light * edge)
	}
	line.Translate(x, y)
}

// timedLines fills scroll with lines that follow the track playing at
// pos: the line at cur lit, and brought to a third of the way down once
// it changes, but none with cur -1 before the first; a click on one seeks
// to it. The lines are held back by lag, how far the glide to the line
// lit has still to go (lyricGlide). foot, if set, follows the lines.
func (a *app) timedLines(c *ui.Context, scroll ui.Element, lines []lyrics.Line, pos time.Duration, cur int, lag float32, st linesStyle, foot func()) {
	pl := a.pl
	g := &a.lyricGlide
	g.line = cur
	if st.stagger && len(g.rows) != len(lines) {
		g.rows = make([]lyricRowGlide, len(lines))
		for i := range g.rows {
			g.rows[i].a = g.a
		}
	} else if !st.stagger {
		g.rows = nil
	}
	// Observe even a wheel at an edge, where the scroll offset cannot change.
	// Leaving the event unhandled preserves MyGo's wheel/trackpad scrolling.
	scroll.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && ev.DY != 0 {
			moving := g.on || g.pending
			g.take(ev.Time, &a.lyricScroll)
			edge := a.lyricScroll.Y <= 0 && ev.DY < 0 || a.lyricScroll.Y >= a.lyricScroll.MaxY && ev.DY > 0
			if moving || edge {
				// MyGo's underlying offset is already at the target. Apply
				// this first delta to the visible position we just caught.
				a.lyricScroll.Y = max(0, min(a.lyricScroll.Y+ev.DY, a.lyricScroll.MaxY))
				g.set = a.lyricScroll.Y
				return true
			}
		}
		return false
	})
	holding := g.holding(c)
	g.dragging = false
	var active ui.Element
	view := scroll.LayoutBounds()
	// Through a long break, three dots where the next line will come (#428).
	d := &a.lyricDots
	dotsOn := false
	if st.dots {
		if next, from, to := interludeAfterLine(lines, cur); next >= 0 && pos >= from && pos < to {
			if !d.shown || d.next != next {
				*d = lyricDots{shown: true, fresh: true, next: next}
			}
			d.from, d.to, dotsOn = from, to, true
		} else if next >= 0 && pos < from && pl.Playing() {
			c.After(from - pos + 20*time.Millisecond)
		}
	} else {
		d.shown = false
	}
	// The room they took in the layout the lines were placed by, and
	// where: they may close up at once this frame.
	dotsLaid, dotsWere, dotsNext := d.space, d.shown, d.next
	scroll.Children(func() {
		column := ui.Column(c).Gap(interludeGap)
		column.Children(func() {
			align := ui.Start
			if st.center {
				align = ui.Center
			}
			beforeInputY := a.lyricScroll.Y
			beforeInputLag := lag
			// Read every row's input before applying transforms or blur.
			// These elements live only in this build, never in app state.
			rows := make([]ui.Element, len(lines))
			var dots ui.Element
			for i, l := range lines {
				// Insert the dots before the next row in layout order, alongside
				// the buttons whose input we collect before painting.
				if d.shown && i == d.next {
					dots = a.interludeDots(c, d, dotsOn, pos, st)
					if dotsOn {
						active = dots
					}
				}
				line := ui.ButtonBase(c.Key(i)).Column().AlignItems(align).Padding(10, 12).Radius(14).Gap(6).FocusRing(false).Label(l.Text)
				rows[i] = line
				// The row keeps its native click and keyboard actions; crossing
				// MyGo's drag threshold cancels the click and pans the list.
				panning := ui.Local(line, "panning", func() bool { return false })
				_, dy, held := line.Dragged()
				if held && (dy != 0 || *panning) {
					*panning = true
					g.take(c.Now(), &a.lyricScroll)
					a.lyricScroll.Y = max(0, min(a.lyricScroll.Y-dy, a.lyricScroll.MaxY))
					g.set, g.dragging, holding = a.lyricScroll.Y, true, true
					lag = 0
					if dy != 0 {
						c.AnimationFrame()
					}
				} else if !held && *panning {
					*panning = false
					g.take(c.Now(), &a.lyricScroll)
					holding, lag = true, 0
				}
			}
			inputScroll := a.lyricScroll.Y - beforeInputY
			st.scrolled += inputScroll
			// A drag catches the spring and moves the offset before painting.
			// Keep the arc/drum in that same frame, including the caught lag.
			st.arcY += inputScroll + lag - beforeInputLag
			column.Translate(0, -lag)
			if dots.Valid() {
				// Keep the intro visible even at the top of the pane.
				edged := st
				edged.edges = false
				a.placeLine(dots, edged, view, lag, lag)
			}
			for i, l := range lines {
				l = a.npLine(l)
				line := rows[i]
				on := i == cur && !dotsOn
				rowLag := lag
				if len(g.rows) > i {
					v, _ := g.rowAt(c.Now(), i)
					rowLag = float32(v)
				}
				bounds := line.LayoutBounds()
				visible := view.H > 0 && bounds.H > 0 && bounds.Y-st.scrolled-rowLag < view.Y+view.H && bounds.Y+bounds.H*1.08-st.scrolled-rowLag > view.Y
				hovered := line.Hovered()
				alpha := float32(0.28)
				if on {
					alpha = 1
				} else if hovered {
					alpha = 0.55
				}
				blur := float32(0)
				if cur >= 0 && !on {
					distance := abs32(float32(i - cur))
					alpha *= 1 - 0.5*clamp01((distance-1)/4)
					if st.blur && visible && !holding && !hovered && !line.FocusVisible() {
						k := 2 * st.blurLevel
						blur = min(4*k, 0.9*distance*k)
					}
				}
				if st.quiet {
					// Nearly gone under a hot comment.
					alpha *= quietFaded
				}
				if hovered {
					line.Background(white.Alpha(0.06))
				}
				scale := float32(1)
				if on {
					scale = 1.06
				}
				if st.center {
					line.TransformOrigin(0.5, 0.5)
				} else {
					line.TransformOrigin(0, 0.5).MarginEnd(max(8, view.W*0.065))
				}
				a.placeLine(line, st, view, lag, rowLag)
				line.AnimatePose(ui.Pose{Scale: scale}, a.npLineMotion())
				lights := visible && a.settings.NpLight && !st.quiet && !holding
				glows := on && lights
				line.Children(func() {
					// The line fades as a pose, in frames that only paint, rather
					// than building the view at the display's rate as it does.
					text := ui.Column(c).AlignItems(align).Gap(6)
					text.AnimatePose(ui.Pose{Fade: 1 - alpha}, ui.Animation{Duration: 380 * time.Millisecond})
					if on || holding || !visible || !st.blur {
						// A newly active row must shed its old depth blur at once,
						// as must rows during manual reading or outside the view.
						text.Jump("depth", 0)
					} else {
						text.Blur(text.AnimateTo("depth", blur, ui.Animation{Duration: 300 * time.Millisecond}))
					}
					var sungAt ui.Element
					hasSung := false
					text.Children(func() {
						sung := ui.Box(c.Key("sung"))
						sungAt, hasSung = sung, true
						sung.Children(func() {
							if len(l.Words) > 0 {
								// Every line of words is built the same, lit or not:
								// the line coming in turned from one text into
								// a run per word, laid out anew, and the
								// lyrics hitched as they moved on (a viewer, 1.3.1).
								// Full motion sweeps across the words. With less motion
								// the original spans brighten in place, one word at a time.
								byWord := on && a.motion != motionFull
								words := ui.RichText(c.Key("words")).FontSize(st.size).FontWeight(st.weight).LineHeight(st.lineHeight).LetterSpacing(npLyricSpacing)
								if st.center {
									words.TextAlign(ui.Center)
								}
								words.Children(func() {
									for wi, wd := range l.Words {
										lit := float32(1)
										if byWord {
											lit = 0.38 + 0.62*wordLit(wd, pos)
										}
										ui.Text(c.Key(wi), wd.Text).TextColor(white.Alpha(lit))
									}
								})
								if byWord && pl.Playing() {
									c.After(40 * time.Millisecond)
								}
								if on && !byWord {
									words.Opacity(0)
									sung.Draw(func(p *ui.Painter, r ui.Rect) { a.paintLineSung(p, r, l, st) })
								}
							} else {
								t := ui.Text(c, l.Text).FontSize(st.size).FontWeight(st.weight).LineHeight(st.lineHeight).LetterSpacing(npLyricSpacing).TextColor(white)
								if st.center {
									t.TextAlign(ui.Center)
								}
							}
						})
						if l.Translation != "" && a.settings.LyricTrans {
							t := ui.Text(c, l.Translation).FontSize(17).FontWeight(600).TextColor(white.Alpha(0.7))
							if st.center {
								t.TextAlign(ui.Center)
							}
						} else if l.Roman != "" && a.settings.LyricRoman {
							// How it reads, where the translation goes (1.4.0).
							t := ui.Text(c.Key("roman"), l.Roman).FontSize(17).FontWeight(600).TextColor(white.Alpha(0.7))
							if st.center {
								t.TextAlign(ui.Center)
							}
						}
					})
					// The glow over the line sung, where it was laid out, outside
					// the text: in it, the depth blur clearing as the line came on
					// cut the glow to the text's box, a hard-edged block for the
					// first 0.3 s of each line (test.41).
					// It is there, faded out, before the line is sung, and comes
					// in on the text's own curve as the line does: built only
					// then, it showed at once, at its full light while the text
					// was still coming in faint, the glow ahead of the line.
					if lights && hasSung {
						if sb, lb := sungAt.LayoutBounds(), line.LayoutBounds(); sb.W > 0 && sb.H > 0 {
							at := ui.Box(c.Key("glow-at")).Absolute().Left(sb.X-lb.X).Top(sb.Y-lb.Y).Size(sb.W, sb.H).PassThrough()
							fade := float32(1)
							if glows {
								fade = 0
								at.Children(func() { a.lineGlow(c, l, st) })
							}
							at.AnimatePose(ui.Pose{Fade: fade}, ui.Animation{Duration: 380 * time.Millisecond})
						}
					}
				})
				if line.Clicked() {
					pl.Seek(l.At - st.shift)
				}
				if on {
					active = line
				}
			}
		})
		if foot != nil {
			foot()
		}
	})
	box := scroll.LayoutBounds()
	// The regular view too: the comments drawer narrows and widens the
	// pane, the lines wrap again, and the offset kept would show lines not
	// sung yet until the next one came (#56).
	focus := lyricFocus{y: st.focusY, top: box.Y, width: box.W, height: box.H, size: st.size,
		tilt: st.tilt, font: a.lyricFamily(), translation: a.settings.LyricTrans, roman: a.settings.LyricRoman}
	// Wait for layout to take the new padding or type size before measuring the target.
	if focus != a.lyricGlide.focus {
		a.lyricGlide.focus = focus
		// The new layout may move the offset to keep it in range: not the
		// listener scrolling.
		a.lyricGlide.reflowed = true
		a.lyricAt = -2
		c.AnimationFrame()
		return
	}
	// Bring the line sung to the center of the arc, or a third of the way down.
	// Not while the listener looks through the lines.
	// The dots through a break are a place of their own to go to.
	at := cur
	if dotsOn {
		at = -3 - d.next
	}
	if (at != a.lyricAt || g.resume) && !holding {
		if st.focusY == 0 {
			box = scroll.Bounds()
		}
		target := float32(0)
		if active.Valid() {
			// Where the glide is going, without where it still is.
			lb := active.LayoutBounds()
			laid := lb.H > 0
			if dotsOn {
				// They grow from nothing: where they will be, open.
				laid, lb.H = lb.W > 0, interludeHeight(st)
			} else if dotsWere && dotsNext <= cur {
				// The dots before it close up: it goes up by their room.
				lb.Y -= dotsLaid
			}
			if laid && box.H > 0 {
				target = lb.Y - box.Y + a.lyricScroll.Y - box.H*0.3
				if st.focusY > 0 {
					target = lb.Y + lb.H/2 - box.Y + a.lyricScroll.Y - st.focusY
				}
			} else {
				return // not laid out yet: the next frame scrolls
			}
		}
		a.lyricAt = at
		a.lyricGlide.to(c, &a.lyricScroll, min(max(0, target), a.lyricScroll.MaxY), st.bounce)
		if a.npK < 0.5 || a.motion == motionOff {
			// Opening: they are there, rather than scrolling as the view grows.
			a.lyricGlide.on = false
		}
	}
}

// lyricFocus records the layout inputs that can move the line relative to the arc.
type lyricFocus struct {
	y, top, width, height, size, tilt float32
	font                              string
	translation, roman                bool
}

// lyricGlide scrolls the lyrics to the line sung with a damped spring.
// ScrollTo moves the offset in every frame,
// and MyGo builds the view again in the frame after each that moved it,
// and its spring creeps over the last pixel for half a second: with a line
// following another every second or two, most of a song. So the offset
// goes to the line at once, in one frame, and the lines are held back by
// what the glide has still to go, its lag, which settles to nothing within
// half a pixel.
type lyricGlide struct {
	on                     bool
	a, b, decay, frequency float64
	start                  time.Time
	// The offset it goes to, set in the next frame (pending), with the lag
	// that holds the lines back from it: the layout of the frame that
	// chose it takes the offset too, the lines built without the lag.
	target  float32
	pending bool
	set     float32 // the offset it set
	// When the listener last scrolled the lines: they stay where they
	// were taken for a while (lyricHold), to pick a line from.
	took  time.Time
	focus lyricFocus
	// The layout changed last frame: an offset moved with it is no
	// scroll of the listener.
	reflowed bool
	rows     []lyricRowGlide
	line     int
	resume   bool // return to the sung line even if its index did not change
	dragging bool
}

type lyricRowGlide struct {
	a, v  float64
	delay time.Duration
	held  float64 // residual position carried with the list during manual reading
}

// lyricHold starts again with each wheel event, drag or momentum update.
const lyricHold = 1500 * time.Millisecond

// holding reports whether the lines stay where the listener scrolled
// them, rather than following the song.
func (g *lyricGlide) holding(c *ui.Context) bool {
	if g.took.IsZero() {
		return false
	}
	if g.dragging {
		g.took = c.Now()
	}
	if left := lyricHold - c.Now().Sub(g.took); left > 0 {
		c.After(left)
		return true
	}
	g.took = time.Time{}
	return false
}

// take cancels a pending target as well as its visible spring. The scroll
// offset must catch what showed, not jump ahead to the automatic target.
func (g *lyricGlide) take(now time.Time, s *ui.ScrollState) {
	lag, _ := g.at(now)
	for i := range g.rows {
		rowLag, _ := g.rowAt(now, i)
		g.rows[i].held = rowLag - lag
	}
	if g.pending {
		s.Y = g.target
	}
	if g.on {
		s.Y = max(0, min(s.Y+float32(lag), s.MaxY))
	}
	g.on, g.pending, g.resume = false, false, true
	g.set, g.took = s.Y, now
}

// lyricOmega is the spring's ω: a line or two away, it comes within half a
// pixel in about 800 ms.
const lyricOmega = 10

// at returns the lag at now, and how fast it changes, in DIPs a second.
func (g *lyricGlide) at(now time.Time) (lag, v float64) {
	if !g.on {
		return 0, 0
	}
	return lyricSpringAt(g.a, g.b, g.decay, g.frequency, max(0, now.Sub(g.start).Seconds()))
}

func lyricSpringAt(a, b, decay, frequency, t float64) (lag, v float64) {
	e := math.Exp(-decay * t)
	if frequency == 0 {
		lag := a + b*t
		return lag * e, (b - decay*lag) * e
	}
	sin, cos := math.Sincos(frequency * t)
	lag = a*cos + b*sin
	return lag * e, (frequency*(b*cos-a*sin) - decay*lag) * e
}

func (g *lyricGlide) rowAt(now time.Time, i int) (lag, v float64) {
	if !g.on {
		if g.resume {
			return g.rows[i].held, 0
		}
		return 0, 0
	}
	r := g.rows[i]
	t := max(0, now.Sub(g.start).Seconds())
	delay := r.delay.Seconds()
	// During the delay, carry the old velocity with drag instead of
	// stopping a row abruptly when the singer moves on quickly.
	drag := math.Exp(-10 * min(t, delay))
	a, v := r.a+r.v*(1-drag)/10, r.v*drag
	if t < delay {
		return a, v
	}
	b := v + g.decay*a
	if g.frequency > 0 {
		b /= g.frequency
	}
	return lyricSpringAt(a, b, g.decay, g.frequency, t-delay)
}

// to scrolls s to target from the next frame, gliding from where it
// shows, at the speed it went if it was on its way.
func (g *lyricGlide) to(c *ui.Context, s *ui.ScrollState, target, bounce float32) {
	now := c.Now()
	lag, v := g.at(now)
	shown := float64(s.Y) + lag
	// Spring speed grows with travel. Keep the usual 35 ms stagger for
	// nearby lines, but shorten it on long seeks so rows cannot overtake
	// their neighbours and stay on top of them when the listener scrolls.
	travel := math.Abs(shown - float64(target))
	stagger := min(1, 4*float64(g.focus.size)/max(1, travel))
	for i := range g.rows {
		rowLag, velocity := g.rowAt(now, i)
		delay := min(time.Duration(abs32(float32(i-g.line)))*35*time.Millisecond, 200*time.Millisecond)
		g.rows[i] = lyricRowGlide{a: float64(s.Y-target) + rowLag, v: velocity,
			delay: time.Duration(float64(delay) * stagger)}
	}
	g.target, g.pending = target, true
	g.resume = false
	g.on = !c.Preferences().ReduceMotion
	g.start, g.a = now, shown-float64(target)
	// Long seeks should land gently as well. Limit the bounce of a jump
	// across many lines without changing the speed of ordinary line changes.
	strength := float64(bounce) * 220 / max(220, travel)
	ratio := 1 - 0.45*strength
	g.decay = lyricOmega * ratio
	g.frequency = lyricOmega * math.Sqrt(1-ratio*ratio)
	g.b = v + g.decay*g.a
	if g.frequency > 0 {
		g.b /= g.frequency
	}
	c.AnimationFrame()
}

// step returns the lag of the lines in this frame, and asks for the next
// while there is one. The listener scrolling stops the glide where it
// shows, and holds the lines there a while.
func (g *lyricGlide) step(c *ui.Context, s *ui.ScrollState) float32 {
	if g.pending {
		s.Y, g.set, g.pending = g.target, g.target, false
	}
	reflowed := g.reflowed
	g.reflowed = false
	lag, v := g.at(c.Now())
	if s.Y != g.set && reflowed {
		g.set = s.Y
	} else if s.Y != g.set {
		// Scrollbar dragging and keyboard scrolling also catch the rows.
		g.take(c.Now(), s)
		return 0
	}
	if !g.on {
		return 0
	}
	if math.Abs(lag) < 0.5 && math.Abs(v) < 20 {
		settled := true
		for i := range g.rows {
			l, speed := g.rowAt(c.Now(), i)
			if math.Abs(l) >= 0.5 || math.Abs(speed) >= 20 {
				settled = false
				break
			}
		}
		if settled {
			g.on = false
			return 0
		}
	}
	c.AnimationFrame()
	return float32(lag)
}

// queuePane lists the whole queue in play order, the track playing marked
// among the others: a click plays one there, and the list stays as it is.
func (a *app) queuePane(c *ui.Context) {
	a.queueRows(c, &a.queueList, &a.queueAt, queueLook{
		text: white, head: white.Alpha(0.5), artist: white.Alpha(0.55), time: white.Alpha(0.4),
		on: white.Alpha(0.12), hover: white.Alpha(0.08), pill: white.Alpha(0.1), dark: a.nowPlaying,
	}, 58, 42)
}

// npLineMotion is how a line grows as it is sung and shrinks back after: a
// spring with motion full, a short ease without one lite, at once off.
func (a *app) npLineMotion() ui.Animation {
	switch a.motion {
	case motionOff:
		return ui.Animation{}
	case motionLite:
		return ui.Animation{Duration: 220 * time.Millisecond, Ease: motionEase}
	}
	return ui.Animation{Spring: ui.SpringOptions{Duration: 600 * time.Millisecond, Bounce: 0.1}}
}
