package netease

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// ncblHost is a log host as tests see it: the files it got, opened.
type ncblHost struct {
	t      *testing.T
	keys   *[][32]byte
	got    []ncblGot
	answer func(name string) string
}

type ncblGot struct {
	cookie, ua, meta string
	action           string
	record           map[string]any
}

func (h *ncblHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t := h.t
	if r.URL.Path != "/api/clientlog/encrypt/upload" || r.URL.Query().Get("multiupload") != "true" {
		t.Errorf("posted to %s", r.URL)
	}
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	part, err := multipart.NewReader(r.Body, params["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if part.FormName() != "file" || !strings.HasPrefix(part.FileName(), "op_") {
		t.Errorf("part %q %q", part.FormName(), part.FileName())
	}
	file, _ := io.ReadAll(part)
	keys := *h.keys
	key := keys[len(keys)-1]
	if key[0] >= 0xa3 {
		key[0] = 0xa2
	}
	head, packed := ncblFrames(t, file, key[:])
	// The meta, under the wrapped key in the header.
	var wrapped [32]byte
	copy(wrapped[:], head[26:58])
	var nonce [12]byte
	copy(nonce[:], head[10:22])
	meta := make([]byte, len(head)-74)
	chacha20XOR(meta, head[74:], &wrapped, binary.LittleEndian.Uint32(head[22:])>>2, &nonce)
	// Raw blocks: the records follow the frame and block headers.
	records := string(packed[4+2+3:])
	if packed[4] != 0x20 {
		records = string(packed[4+3+3:])
	}
	fields := strings.Split(strings.TrimSuffix(records, "\n"), "\x01")
	if len(fields) != 3 || !strings.HasSuffix(records, "\n") {
		t.Fatalf("records %q", records)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(fields[2]), &rec); err != nil {
		t.Fatal(err)
	}
	h.got = append(h.got, ncblGot{r.Header.Get("Cookie"), r.Header.Get("User-Agent"), string(meta), fields[1], rec})
	w.Write([]byte(h.answer(part.FileName())))
}

func ncblTestSetup(t *testing.T, hosts ...string) *[][32]byte {
	t.Helper()
	oldHosts, oldJar, oldRandom := ncblHosts, httpClient.Jar, ncblRandomly
	t.Cleanup(func() { ncblHosts, httpClient.Jar, ncblRandomly = oldHosts, oldJar, oldRandom })
	ncblHosts = hosts
	httpClient.Jar, _ = cookiejar.New(nil)
	keys := &[][32]byte{}
	ncblRandomly = func() (ncblRandom, error) {
		r, err := newNCBLRandom()
		*keys = append(*keys, r.key)
		return r, err
	}
	return keys
}

// A start and an end go as two files, _plv then _pld, each with the session
// of the one signed in and the Windows client's identity; signed out,
// nothing goes.
func TestScrobbleNCBL(t *testing.T) {
	h := &ncblHost{t: t, answer: func(name string) string {
		return fmt.Sprintf(`{"code":200,"data":{"successfiles":[%q]}}`, name)
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	h.keys = ncblTestSetup(t, srv.URL)

	p := ScrobblePlay{ID: 7, Source: 30, Duration: 200 * time.Second, Level: "lossless", Fee: 8}
	if err := ScrobbleStart(p); !errors.Is(err, ErrNotSignedIn) {
		t.Fatalf("signed out: %v", err)
	}
	httpClient.Jar.SetCookies(siteURL, []*http.Cookie{{Name: "MUSIC_U", Value: "listener"}, {Name: "__csrf", Value: "c"}, {Name: "NMTID", Value: "n"}})
	if err := ScrobbleStart(p); err != nil {
		t.Fatal(err)
	}
	if err := ScrobbleEnd(p, 61, false); err != nil {
		t.Fatal(err)
	}
	if len(h.got) != 2 || h.got[0].action != "_plv" || h.got[1].action != "_pld" {
		t.Fatalf("got %+v", h.got)
	}
	for _, g := range h.got {
		for _, want := range []string{"MUSIC_U=listener", "__csrf=c", "NMTID=n", "os=pc", "appver=3.1.17.204416", "deviceId=" + device()} {
			if !strings.Contains(g.cookie, want) {
				t.Errorf("cookie %q lacks %q", g.cookie, want)
			}
		}
		if !strings.Contains(g.meta, `"MUSIC_U":"listener"`) || !strings.Contains(g.meta, `"os":"pc"`) {
			t.Errorf("meta %s", g.meta)
		}
		if !strings.Contains(g.ua, "NeteaseMusicDesktop/3.1.17") {
			t.Errorf("ua %q", g.ua)
		}
		r := g.record
		if r["id"] != "7" || r["sourceId"] != "30" || r["sourcetype"] != "list" || r["resource_time"] != 200.0 || r["bitrate"] != 999.0 || r["bitrate_level"] != "lossless" || r["fee"] != 8.0 {
			t.Errorf("%s %v", g.action, r)
		}
	}
	if pld := h.got[1].record; pld["time"] != 61.0 || pld["realtime"] != 61.0 || pld["end"] != "ui" {
		t.Errorf("pld %v", pld)
	}
	if _, has := h.got[0].record["time"]; has {
		t.Error("plv has a time")
	}

	ScrobbleEnd(ScrobblePlay{ID: 8}, 180, true)
	if pld := h.got[2].record; pld["end"] != "playend" || pld["sourceId"] != "8" || pld["sourcetype"] != "track" || pld["bitrate_level"] != "exhigh" {
		t.Errorf("ended pld %v", pld)
	}
}

// A file counts as taken only if NetEase names it among the files it took.
func TestScrobbleNCBLNotTaken(t *testing.T) {
	for _, answer := range []string{
		`{"code":200,"data":{"successfiles":[]}}`,
		`{"code":200,"data":{"successfiles":["op_1_0_1"]}}`,
		`{"code":400,"data":{"rate":0.5}}`,
		`not json`,
	} {
		h := &ncblHost{t: t, answer: func(string) string { return answer }}
		srv := httptest.NewServer(h)
		h.keys = ncblTestSetup(t, srv.URL)
		httpClient.Jar.SetCookies(siteURL, []*http.Cookie{{Name: "MUSIC_U", Value: "listener"}})
		if err := ScrobbleStart(ScrobblePlay{ID: 7}); err == nil {
			t.Errorf("%s: taken", answer)
		}
		srv.Close()
	}
}

// When the client log host cannot be reached the file goes to the next;
// one that answered, even with an error, is not sent elsewhere.
func TestScrobbleNCBLFallback(t *testing.T) {
	h := &ncblHost{t: t, answer: func(name string) string {
		return fmt.Sprintf(`{"code":200,"data":{"successfiles":[%q]}}`, name)
	}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close() // refuses connections

	h.keys = ncblTestSetup(t, down.URL, srv.URL)
	httpClient.Jar.SetCookies(siteURL, []*http.Cookie{{Name: "MUSIC_U", Value: "listener"}})
	if err := ScrobbleStart(ScrobblePlay{ID: 7}); err != nil {
		t.Fatal(err)
	}
	if len(h.got) != 1 {
		t.Fatalf("%d files", len(h.got))
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer failing.Close()
	ncblHosts = []string{failing.URL, srv.URL}
	if err := ScrobbleStart(ScrobblePlay{ID: 7}); err == nil {
		t.Fatal("503 taken")
	}
	if len(h.got) != 1 {
		t.Fatalf("sent again after an answer: %d files", len(h.got))
	}
}

func TestScrobbleWay(t *testing.T) {
	for in, want := range map[string]string{"": "ncbl", "ncbl": "ncbl", "weblog": "weblog", " WebLog ": "weblog", "x": "ncbl"} {
		if got := scrobbleWayFrom(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
