package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/automix"
	"netease-music-mygo/internal/player"
	"netease-music-mygo/internal/speech"
)

// The models of smart transitions' full tier (#394): downloaded on the
// listener's word into the models' directory, beside the captions', whose
// ONNX Runtime they share; run in a helper process (internal/automix)
// while smart transitions are on.

// These find, download and run the models; tests replace them.
var (
	automixAvailable = automix.Available
	automixInstalled = automix.Installed
	downloadAutomix  = automix.Download
	removeAutomix    = automix.Remove
	newBeatFinder    = func(dir string) (beatFinder, error) { return automix.NewLocal(dir) }
)

// A beatFinder hears beats (automix.Analyzer).
type beatFinder interface {
	Beats(ctx context.Context, mono []float32) (automix.Grid, error)
	Close()
}

// A stemFinder parts a stretch of a song into its stems (automix.Analyzer).
type stemFinder interface {
	Stems(ctx context.Context, pcm []float32, rate int, path string) (automix.Stems, error)
}

// stemsKept is how many stem files stay in the cache: the two sides of the
// transition coming and of the one before, which may still be playing.
const stemsKept = 4

// stemsDir is where the stems of the songs about to meet are written.
func stemsDir() (string, error) {
	dir, err := mygo.App.Path(mygo.PathCache)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "automix-stems"), nil
}

// stemsFor is the player's StemFinder on f: each stretch written under
// dir by its key, the oldest files beyond stemsKept removed first.
func stemsFor(f stemFinder, dir string) player.StemFinder {
	return func(ctx context.Context, key string, pcm []float32, rate int) (automix.Stems, error) {
		pruneStems(dir, stemsKept-1)
		return f.Stems(ctx, pcm, rate, filepath.Join(dir, key+".stems"))
	}
}

// pruneStems removes all but the keep newest stem files in dir.
func pruneStems(dir string, keep int) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		path string
		at   int64
	}
	var fs []file
	for _, e := range es {
		if i, err := e.Info(); err == nil && !e.IsDir() {
			fs = append(fs, file{filepath.Join(dir, e.Name()), i.ModTime().UnixNano()})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].at > fs[j].at })
	for _, f := range fs[min(keep, len(fs)):] {
		os.Remove(f.path)
	}
}

// automixState is the models': whether they are installed or downloading,
// and the helper that runs them, while it may.
type automixState struct {
	model  modelState
	finder beatFinder
	asking bool // the dialog before the download is open
}

// automixReady reports whether the models are installed, looking once.
func (a *app) automixReady() bool {
	m := &a.automix.model
	if !m.checked {
		m.checked = true
		if dir, err := modelDir(); err == nil {
			m.installed = automixAvailable() && automixInstalled(dir)
		}
	}
	return m.installed
}

// smartLevel is the value 歌曲过渡 shows under 智能混音: 完全体 where the
// models are used, nothing otherwise.
func (a *app) smartLevel() string {
	if a.automixInUse() {
		return "完全体"
	}
	return ""
}

// automixInUse reports whether smart transitions use the models: on, the
// models installed, and the listener chose to.
func (a *app) automixInUse() bool {
	return a.smartTransition() && a.automixReady() && a.settings.AutomixUse
}

// useAutomix gives the player the models while smart transitions are on
// and they are installed, and lets the helper go otherwise.
func (a *app) useAutomix() {
	if a.pl == nil {
		return
	}
	on := a.automixInUse()
	st := &a.automix
	if on && st.finder == nil {
		dir, err := modelDir()
		if err != nil {
			return
		}
		f, err := newBeatFinder(dir)
		if err != nil {
			// Not the runtime downloaded, or no executable to run: the
			// tier without, as if not installed.
			st.model.installed = false
			return
		}
		st.finder = f
	}
	if !on && st.finder != nil {
		st.finder.Close()
		st.finder = nil
	}
	a.pl.Beats, a.pl.Stems = nil, nil
	if st.finder != nil {
		a.pl.Beats = player.BeatFinder(st.finder.Beats)
		if sf, ok := st.finder.(stemFinder); ok {
			if dir, err := stemsDir(); err == nil {
				a.pl.Stems = stemsFor(sf, dir)
			}
		}
	}
}

// startAutomixDownload downloads the models, its progress shown as it goes.
func (a *app) startAutomixDownload() {
	m := &a.automix.model
	if m.downloading || m.installed || !automixAvailable() {
		return
	}
	dir, err := modelDir()
	if err != nil {
		m.err = "无法保存模型"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.downloading, m.err, m.cancel = true, "", cancel
	m.done, m.total = 0, automix.Size(dir)
	go func() {
		var shown int64
		err := downloadAutomix(ctx, dir, func(done, total int64) {
			if done-shown < 1<<20 && done < total {
				return
			}
			shown = done
			a.post(func() {
				m.done, m.total = done, total
				if a.settingsView.open {
					a.redraw()
				}
			})
		})
		a.post(func() {
			if a.settingsView.open {
				a.redraw()
			}
			m.downloading, m.cancel = false, nil
			switch {
			case err == nil:
				m.installed, m.checked = true, true
				a.useAutomix()
			case ctx.Err() != nil:
			default:
				m.err = "下载失败，请检查网络后重试"
			}
		})
	}()
}

// cancelAutomixDownload stops the download, keeping what came in for the
// next.
func (a *app) cancelAutomixDownload() {
	if m := &a.automix.model; m.cancel != nil {
		m.cancel()
	}
}

// deleteAutomix lets the helper go and removes the models, and the
// runtime too unless captions use it.
func (a *app) deleteAutomix() {
	m := &a.automix.model
	if !m.installed {
		return
	}
	m.installed = false
	a.useAutomix()
	dir, err := modelDir()
	if err != nil {
		return
	}
	captions := a.modelReady()
	stems, _ := stemsDir()
	go func() {
		removeAutomix(dir)
		if stems != "" {
			os.RemoveAll(stems)
		}
		if !captions {
			removeRuntime(dir)
		}
	}()
}

// removeRuntime removes the ONNX Runtime the captions and the models share.
var removeRuntime = speech.RemoveRuntime

// automixRow is the models' row, under 歌曲过渡 while it is 智能: where
// their download stands is its value.
func (a *app) automixRow(k *settingsKit, on bool) {
	if !on && !k.searching {
		return
	}
	m := &a.automix.model
	var desc string
	switch {
	case !automixAvailable():
		desc = "设备不支持"
	case m.downloading:
		desc = fmt.Sprintf("正在下载 %s / %s", megabytes(m.done), megabytes(m.total))
	case a.automixReady():
		desc = "已下载，占用 " + megabytes(automix.DiskSize())
	case m.err != "":
		desc = m.err
	default:
		size := automix.DiskSize()
		if dir, err := modelDir(); err == nil {
			size = automix.Size(dir)
		}
		desc = "未下载，约 " + megabytes(size)
	}
	k.rowOf(settingRow{label: "完全体模型", desc: desc, keep: true, sub: true,
		tip: "用 AI 把歌里的鼓、贝斯和人声分开来接，过渡更干净。使用时后台会额外占用较多内存"}, func() {
		switch {
		case !automixAvailable():
		case m.downloading:
			if k.button("automix-model", "取消", nil, false, false).Clicked() {
				a.cancelAutomixDownload()
			}
		case a.automixReady():
			k.confirm("automix-model", "删除", false, a.deleteAutomix)
		default:
			if k.button("automix-model", "下载", nil, false, false).Clicked() {
				a.automix.asking = true // told what it costs first
			}
		}
	})
}

// automixDownloadDialog says what the full-tier models cost before they
// are downloaded: the size, and the memory they take while in use.
func (a *app) automixDownloadDialog(c *ui.Context) {
	a.dialog(c, "automix-download", 0.35, &a.automix.asking, func(panel ui.Element) {
		a.dialogPane(panel, 26, false)
		ink := a.inkOn(false)
		panel.Width(420).TextColor(ink.text)
		size := automix.DiskSize()
		if dir, err := modelDir(); err == nil {
			size = automix.Size(dir)
		}
		dialogHeader(c, ink, "下载完全体模型？", "", func() { a.automix.asking = false })
		// What it costs, set apart in the color of the settings' cautions.
		ui.Column(c).Padding(0, 28).Children(func() {
			ui.Row(c).Padding(12, 14).Gap(10).Radius(14).Background(warnColor.Alpha(0.14)).Children(func() {
				ui.Icon(c, iconWarn).Size(18, 18).Shrink(0).TextColor(warnColor)
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, "使用时会额外占用 400 MB～1 GB 内存").FontSize(14.5).FontWeight(600).LineHeight(1.4)
					ui.Text(c, "每次换歌前后约两分钟，后台还会占用一部分 CPU").FontSize(12.5).TextColor(ink.muted).LineHeight(1.4)
				})
			})
		})
		ui.Text(c, "模型约 "+megabytes(size)+"。内存不大或常边听歌边打游戏的，建议只用普通的智能混音。下载后需打开「使用完全体」才生效。").
			FontSize(12.5).TextColor(ink.muted).LineHeight(1.4).Padding(10, 28, 0, 28)
		dialogFooter(c, func() {
			if settingButton(c.Key("cancel"), ink, "取消", nil, false, false).AutoFocus().Clicked() {
				a.automix.asking = false
			}
			if primaryButton(c.Key("ok"), "下载", nil, a.pal, false).Clicked() {
				a.automix.asking = false
				a.startAutomixDownload()
			}
		})
	})
}
