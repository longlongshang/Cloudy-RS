package app

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A font id kept in settings but no longer on offer reads as the default,
// rather than as a family no one has.
func TestFontFamilyOfUnknownFont(t *testing.T) {
	a := newTestApp()
	a.settings.Font = "gone"
	if got := a.fontFamily(); got != defaultFontFamily() {
		t.Errorf("family = %q, want the default %q", got, defaultFontFamily())
	}
	a.settings.Font = "simsun"
	if got := a.fontFamily(); got != "SimSun" {
		t.Errorf("family = %q, want SimSun", got)
	}
}

// Segoe UI drew Windows's Latin text and left Han characters to fallbacks,
// so the default has to name a Chinese family there.
func TestDefaultFontNamesChineseFamilyOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows lacks a Chinese default")
	}
	if defaultFontFamily() == "" {
		t.Error("the default font leaves Han characters to the system's fallback")
	}
}

// A font beyond those on offer is kept by its family or file, and the
// default draws what it lacks.
func TestCustomFonts(t *testing.T) {
	f := fontOf("sys:Segoe Print")
	if f.label != "Segoe Print" || f.family != "Segoe Print" || !f.custom() {
		t.Fatalf("system font: %+v", f)
	}
	f = fontOf("file:MyFont.ttf")
	if f.label != "MyFont" || f.imported != "MyFont.ttf" || f.family != importedFamily("MyFont.ttf") {
		t.Fatalf("imported font: %+v", f)
	}
	if fontOf("file:../evil.ttf").id != "" || fontOf("sys:").id != "" {
		t.Fatal("a font id out of bounds was taken")
	}
	if fontOf("wenkai").custom() {
		t.Fatal("a font on offer counts as custom")
	}
	a := newTestApp()
	a.settings.Font = "sys:Segoe Print"
	got := a.fontFamily()
	if def := defaultFontFamily(); def != "" && got != "Segoe Print, "+def {
		t.Fatalf("family %q has no fallback", got)
	}
}

// Opening the font settings used to read every bundled font into memory:
// tens of MB for a font the listener never picks.
func TestFontSettingsReadNoFontFiles(t *testing.T) {
	reads := 0
	old := readFontFile
	readFontFile = func(name string) ([]byte, error) {
		reads++
		return old(name)
	}
	defer func() { readFontFile = old }()
	a := newTestApp()
	a.settings = defaultSettings()
	a.settingsView.open, a.settingsView.tab = true, settingsAppearance
	tt := ui.NewTester(a.view, 1000, 700)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if a.fontList == nil {
		t.Fatal("the font settings did not show the fonts on offer")
	}
	// The files were read on a goroutine: give one time to have read them.
	for deadline := time.Now().Add(300 * time.Millisecond); reads == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if reads != 0 {
		t.Fatalf("the font settings read %d font files, want none until one is picked", reads)
	}
}

// #408: English and Japanese can read in fonts of their own, the app's
// and the lyrics', each following Chinese until chosen; with none chosen
// the family is the Chinese font's, as before.
func TestFontsByLanguage(t *testing.T) {
	a := newTestApp()
	s := &a.settings
	s.Font = "simsun"
	if got := a.fontFamily(); got != "SimSun" {
		t.Fatalf("no language apart: family %q", got)
	}
	*a.fontSetting(false, langLatin) = "sys:Segoe UI"
	if got := a.fontFamily(); got != uiScriptFamily {
		t.Fatalf("English apart: family %q", got)
	}
	// The lyrics follow the app, English included.
	if got := a.lyricFamily(); got != uiScriptFamily {
		t.Fatalf("lyrics following the app: family %q", got)
	}
	// Their own Japanese keeps the app's Chinese and English.
	*a.fontSetting(true, langJapanese) = "kaiti"
	if got := a.lyricFamily(); got != lyricScriptFamily {
		t.Fatalf("lyrics' Japanese apart: family %q", got)
	}
	l := ui.ShapeText("Hi 中文", ui.Font{Family: a.lyricFamily(), Size: 20}, 0)
	if l == nil {
		t.Fatal("no layout")
	}
	if a.fontSetting(false, langChinese) != &s.Font || a.fontSetting(true, langChinese) != &s.LyricFont ||
		a.fontSetting(false, langJapanese) != &s.FontJa || a.fontSetting(true, langLatin) != &s.LyricFontLatin {
		t.Fatal("a language's font is kept in the wrong setting")
	}
	// Choosing the Chinese font for English is no font apart.
	s.FontLatin, s.LyricFontJa = "simsun", ""
	if got := a.fontFamily(); got != "SimSun" {
		t.Fatalf("English in the Chinese font: family %q", got)
	}
}

// The font settings show the language, under it the two fonts of the
// language chosen, and the first choice of English follows Chinese.
func TestFontLanguageRows(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settingsView.open, a.settingsView.tab = true, settingsAppearance
	tt := ui.NewTester(a.view, 1000, 2400)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	for _, name := range []string{"字体语言", "界面字体", "歌词字体"} {
		if _, ok := tt.Find(name); !ok {
			t.Fatalf("no %s", name)
		}
	}
	a.settingsView.fontLang = langLatin
	tt.Frame()
	if _, ok := tt.Find(followChinese); !ok {
		t.Fatal("English's fonts do not follow Chinese")
	}
	if _, ok := tt.Find(followUIFont); ok {
		t.Fatal("English's lyrics font still shows the Chinese one's choice")
	}
}
