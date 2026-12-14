package app

import "github.com/egoist/mygo/ui"

// followUIFont is the lyrics' font choice that takes the app's.
const followUIFont = "跟随界面字体"

// followChinese is the choice of a language other than Chinese that
// takes the font of Chinese.
const followChinese = "跟随中文"

// fontRows are the settings of the app's font and the lyrics': the
// language they are chosen for, and under it the two fonts of that
// language.
func (a *app) fontRows(c *ui.Context, k *settingsKit) {
	lang := &a.settingsView.fontLang
	*lang = min(max(*lang, 0), len(fontLangs)-1)
	k.row("字体语言", "分别为中文、英文和日文选择字体。英文包括字母和数字；日文包括假名，以及带假名的句子里的汉字", func() {
		labels := make([]string, len(fontLangs))
		for i, l := range fontLangs {
			labels[i] = l.label
		}
		k.choose("font-lang", "字体语言", fontLangs[*lang].label, labels, func(i int) { *lang = i })
	})
	uiDesc := "界面与评论使用的字体"
	lyricDesc := "播放页歌词与桌面歌词使用的字体，默认跟随界面字体"
	if *lang != langChinese {
		uiDesc = "界面与评论里" + fontLangs[*lang].label + "使用的字体，默认跟随中文"
		lyricDesc = "歌词里" + fontLangs[*lang].label + "使用的字体，默认跟随歌词的中文字体"
	}
	k.sub("界面字体", uiDesc, true, func() {
		a.fontSelect(c, "font", "界面字体", false, *lang)
	})
	k.sub("歌词字体", lyricDesc, true, func() {
		a.fontSelect(c, "lyric-font", "歌词字体", true, *lang)
	})
}

// fontSelect chooses the font of a language, the lyrics' or the app's,
// among those on offer, each shown in itself, the last choice opening the
// picker of the system's. The first choice of the lyrics' Chinese follows
// the app's font; that of another language follows Chinese.
func (a *app) fontSelect(c *ui.Context, key, label string, lyric bool, lang int) {
	id := a.fontSetting(lyric, lang)
	fonts := a.fontChoices()
	// The font chosen in the picker shows among those on offer.
	if cur := fontOf(*id); cur.custom() {
		fonts = append(fonts[:len(fonts):len(fonts)], cur)
	}
	labels := make([]string, 0, len(fonts)+2)
	chosen := fontOf(*id).label
	follow := ""
	switch {
	case lang != langChinese:
		follow = followChinese
	case lyric:
		follow = followUIFont
	}
	if follow != "" {
		labels = append(labels, follow)
		if *id == "" {
			chosen = follow
		}
	}
	for _, f := range fonts {
		labels = append(labels, f.label)
	}
	labels = append(labels, moreFonts)
	own := func(label string) string {
		switch label {
		case followUIFont:
			return a.fontFamily()
		case followChinese:
			// The lyrics' Chinese, or the app's where they follow it.
			return familyOf(*a.fontSetting(lyric && a.settings.LyricFont != "", langChinese))
		}
		for _, f := range fonts {
			// A font that comes as a file shows in itself only once it is
			// loaded: loading them all for the list would keep tens of MB
			// for a font the listener never picks (loadFontOf).
			if f.label == label && f.id != "" && a.fontsLoaded[f.id] {
				return f.family
			}
		}
		return defaultFontFamily()
	}
	if !a.valueSelect(c.Key(key), label, &chosen, labels, own) {
		return
	}
	switch chosen {
	case moreFonts:
		a.openFontPicker(lyric, lang)
		return
	case follow:
		*id = ""
	default:
		for _, f := range fonts {
			if f.label == chosen {
				*id = f.id
				if follow != "" && f.id == "" {
					// 默认 where "" follows: the default font, not the one
					// followed.
					*id = "default"
				}
			}
		}
	}
	a.loadFont()
	a.changed()
}
