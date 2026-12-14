package netease

import "testing"

// What a device of NetEase's play record is comes from its picture.
func TestListenKindFromIcon(t *testing.T) {
	for icon, want := range map[string]string{
		"https://p6.music.126.net/obj/wonDlsKUwrLClGjCm8Kx/58381936182/e7ef/dc13/f195/dba964f324f933a592d1d98f1cf6fb13.png": "phone",
		"https://p6.music.126.net/obj/wonDlsKUwrLClGjCm8Kx/58381934632/737d/2408/eaf0/30d995cdaf79a559770434df5d8b56aa.png": "pc",
		"https://p5.music.126.net/obj/wonDlsKUwrLClGjCm8Kx/59644913514/e8bc/23c7/1a8f/7c9555385e69ce4259b4b832f4f9db02.png": "",
		"": "",
	} {
		if got := listenKind(icon); got != want {
			t.Errorf("%s: %q, want %q", icon, got, want)
		}
	}
}
