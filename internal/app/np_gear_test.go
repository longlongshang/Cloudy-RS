package app

import "testing"

// Now Playing's gear opens the settings at 播放页 or 歌词, whichever was
// last looked at from there; at first, at those of the tab showing. A
// category chosen in settings opened elsewhere does not count.
func TestNpGearKeepsTheCategory(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.npPane = paneLyrics
	if got := a.npSettingsAt(); got != settingsLyrics {
		t.Fatalf("at first the lyrics tab opens %v", got)
	}
	gear := func() {
		a.openSettingsAt(a.npSettingsAt())
		a.settingsView.fromNp = true
	}
	gear()
	a.keepNpGear(settingsNowPlaying)
	a.keepNpGear(settingsAccount) // looked at, but not one of the two
	a.settingsView.open = false
	if got := a.npSettingsAt(); got != settingsNowPlaying {
		t.Fatalf("after 播放页 was chosen, the gear opens %v", got)
	}
	a.openSettings()
	a.keepNpGear(settingsLyrics)
	if got := a.npSettingsAt(); got != settingsNowPlaying {
		t.Fatalf("settings opened elsewhere changed the gear's to %v", got)
	}
	if a.settings.NpGear != "nowPlaying" {
		t.Fatalf("kept %q", a.settings.NpGear)
	}
}
