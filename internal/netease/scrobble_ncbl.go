package netease

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Plays told through the web player's log (/api/feedback/weblog, as the
// macOS client, see scrobble.go) count on the day and are gone a day later:
// of 936 plays told from 11-10 to 12-07, 908 were no longer in the
// account's play history on 12-08 (nya-owo/cloudy#452). NetEase's desktop
// client tells its plays otherwise: an encrypted log file (ncbl.go) with a
// "_plv" record as a song starts and a "_pld" as it ends, uploaded to the
// client log host. ScrobbleStart and ScrobbleEnd send those, as the
// Windows client the app already speaks as (eapiClient).

// ScrobbleWay is how plays are told to NetEase: "ncbl", the desktop
// client's log files, or "weblog", the macOS client's web log. The
// environment's CLOUDY_SCROBBLE chooses, to compare the two on one account.
var ScrobbleWay = scrobbleWayFrom(os.Getenv("CLOUDY_SCROBBLE"))

func scrobbleWayFrom(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "weblog") {
		return "weblog"
	}
	return "ncbl"
}

// ncblHosts are where the log files go, in order: the client log host, and
// NetEase's main host, which the client also knows, for when the first
// cannot be reached (Heartbeat saw its TLS handshake fail). Only a failure
// to reach one moves to the next: a file one answered is not sent twice.
var ncblHosts = []string{"https://clientlog3.music.163.com", "https://music.163.com"}

const ncblUploadPath = "/api/clientlog/encrypt/upload?multiupload=true"

// ScrobblePlay is a song played, as the logs tell it.
type ScrobblePlay struct {
	ID       int64
	Source   int64         // the playlist or album it plays from; 0 if none
	Duration time.Duration // the song's length
	Level    string        // the quality it plays at, as "exhigh"; "" if unknown
	Fee      int
}

// ScrobbleStart tells NetEase the listener signed in started to play p: it
// shows in their recent plays.
func ScrobbleStart(p ScrobblePlay) error {
	return ncblScrobble(p, "_plv", 0, false)
}

// ScrobbleEnd tells NetEase the listener stopped playing p after seconds
// heard, ended if it played to its end: it counts in their listening.
func ScrobbleEnd(p ScrobblePlay, seconds int, ended bool) error {
	return ncblScrobble(p, "_pld", max(seconds, 0), ended)
}

func ncblScrobble(p ScrobblePlay, action string, seconds int, ended bool) error {
	session := httpClient.Jar.Cookies(siteURL)
	cookies := map[string]string{}
	for _, c := range session {
		cookies[c.Name] = c.Value
	}
	if cookies["MUSIC_U"] == "" {
		return ErrNotSignedIn
	}
	ctx := newNCBLContext(cookies, device())
	now := time.Now()
	var data map[string]any
	if action == "_plv" {
		data = ncblPlv(ctx, p, now)
	} else {
		data = ncblPld(ctx, p, seconds, ended, now)
	}
	body, err := ncblRecord(now, action, data)
	if err != nil {
		return err
	}
	meta, err := json.Marshal(ctx.meta())
	if err != nil {
		return err
	}
	rnd, err := ncblRandomly()
	if err != nil {
		return err
	}
	file := ncblEncode(meta, body, rnd)
	if err := ncblUpload(ctx, file); err != nil {
		return fmt.Errorf("netease: scrobble %s: %w", action, err)
	}
	return nil
}

// ncblRandomly makes a file's random parts; tests see them.
var ncblRandomly = newNCBLRandom

// ncblContext is the client a log file says it comes from: the Windows
// client of eapiClient, with the session signed in.
type ncblContext struct {
	version, versionCode string
	osver, channel       string
	deviceID             string
	cookies              map[string]string
	wnmcid               string
}

func newNCBLContext(cookies map[string]string, deviceID string) ncblContext {
	// "3.1.17.204416": the version, then the build.
	version, code := eapiClient["appver"], ""
	if i := strings.LastIndex(version, "."); i > 0 {
		version, code = version[:i], version[i+1:]
	}
	wnmcid := cookies["WNMCID"]
	if wnmcid == "" {
		var b [3]byte
		rand.Read(b[:])
		wnmcid = fmt.Sprintf("%s.%d.01.0", hex.EncodeToString(b[:]), time.Now().UnixMilli())
	}
	return ncblContext{
		version:     version,
		versionCode: code,
		osver:       eapiClient["osver"],
		channel:     eapiClient["channel"],
		deviceID:    deviceID,
		cookies:     cookies,
		wnmcid:      wnmcid,
	}
}

// meta is the client's cookies, which a log file carries encrypted, and
// which go as the upload's cookies too, in this order.
func (c ncblContext) meta() ncblMeta {
	nnid := c.cookies["_ntes_nnid"]
	if nnid == "" {
		nnid = ","
	}
	return ncblMeta{
		{"JSESSIONID-WYYY", c.cookies["JSESSIONID-WYYY"]},
		{"MUSIC_U", c.cookies["MUSIC_U"]},
		{"NMTID", c.cookies["NMTID"]},
		{"WEVNSM", "1.0.0"},
		{"WNMCID", c.wnmcid},
		{"__csrf", c.cookies["__csrf"]},
		{"_iuqxldmzr_", "33"},
		{"_ntes_nnid", nnid},
		{"_ntes_nuid", c.cookies["_ntes_nuid"]},
		{"appver", c.version + "." + c.versionCode},
		{"channel", c.channel},
		{"clientSign", ""},
		{"deviceId", c.deviceID},
		{"mode", ""},
		{"ntes_kaola_ad", "1"},
		{"os", "pc"},
		{"osver", c.osver},
	}
}

// ncblMeta is name and value pairs, kept in order as JSON.
type ncblMeta [][2]string

func (m ncblMeta) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range m {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv[0])
		v, _ := json.Marshal(kv[1])
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (m ncblMeta) cookie() string {
	parts := make([]string, 0, len(m)+1)
	for _, kv := range m {
		parts = append(parts, kv[0]+"="+kv[1])
		if kv[0] == "__csrf" {
			parts = append(parts, "__remember_me=true")
		}
	}
	return strings.Join(parts, "; ")
}

// ncblBitrate is the bit rate, in kbps, the desktop client logs for a
// quality level.
func ncblBitrate(level string) (int, string) {
	switch level {
	case "standard":
		return 128, level
	case "higher":
		return 192, level
	case "", "exhigh":
		return 320, "exhigh"
	default: // lossless, hires and above
		return 999, level
	}
}

func ncblSource(p ScrobblePlay) (id, kind string) {
	if p.Source > 0 {
		return strconv.FormatInt(p.Source, 10), "list"
	}
	return strconv.FormatInt(p.ID, 10), "track"
}

// ncblPlv is the record of a song starting, as the desktop client writes
// it (util/ncbl.js's buildPlv).
func ncblPlv(c ncblContext, p ScrobblePlay, now time.Time) map[string]any {
	bitrate, level := ncblBitrate(p.Level)
	source, kind := ncblSource(p)
	ms := now.UnixMilli()
	return map[string]any{
		"mode":              "circulation",
		"download":          0,
		"alg":               "",
		"status":            "front",
		"id":                strconv.FormatInt(p.ID, 10),
		"bitrate":           bitrate,
		"type":              "song",
		"is_listentogether": 0,
		"source":            "list",
		"is_heart":          0,
		"resource_ratio":    "",
		"resource_time":     int(p.Duration.Seconds()),
		"musiceffect_id":    "",
		"app_mode":          2,
		"bitrate_level":     level,
		"_addrefer": fmt.Sprintf("[F:63][%d#933#%s#%s#c9156c3][e][2][23][cell_pc_songlist_song:2|page_pc_songlist_songflow|page_mine_like_music][%d:song:x:x|:::|%s:list::]",
			ms, c.version, c.versionCode, p.ID, source),
		"_multirefers": []string{
			"[F:26][s][18][_ai]",
			"[F:26][s][12][_ai]",
			fmt.Sprintf("[F:63][%d#933#%s#%s#c9156c3][e][2][8][cell_pc_main_tab_entrance:6|page_pc_main_tab][我喜欢的音乐:spm::|:::]", ms, c.version, c.versionCode),
			"[F:26][s][5][_ai]",
			"[F:26][s][0][_ai]",
		},
		"vipType":         "",
		"fee":             p.Fee,
		"file":            4,
		"rightSource":     0,
		"sourceId":        source,
		"sourcetype":      kind,
		"libra_abt":       "",
		"channel":         c.channel,
		"curStartChannel": "",
	}
}

// ncblPld is the record of a song ending after seconds heard (buildPld).
func ncblPld(c ncblContext, p ScrobblePlay, seconds int, ended bool, now time.Time) map[string]any {
	bitrate, level := ncblBitrate(p.Level)
	source, kind := ncblSource(p)
	ms := now.UnixMilli()
	end := "ui"
	if ended {
		end = "playend"
	}
	return map[string]any{
		"mode":              "circulation",
		"download":          0,
		"alg":               "",
		"status":            "front",
		"id":                strconv.FormatInt(p.ID, 10),
		"time":              seconds,
		"type":              "song",
		"is_listentogether": 0,
		"source":            "list",
		"is_heart":          0,
		"realtime":          seconds,
		"resource_ratio":    "",
		"resource_time":     int(p.Duration.Seconds()),
		"musiceffect_id":    "1001",
		"app_mode":          1,
		"lyriceffect":       "default",
		"displayMode":       "classic",
		"bitrate":           bitrate,
		"bitrate_level":     level,
		"_addrefer": fmt.Sprintf("[F:63][%d#616#%s#%s#c9156c3][e][2][92][btn_pc_cover_play|cell_pc_songlist_song:6|page_pc_songlist_songflow|page_mine_like_music][:::|%d:song:x:x|:::|%s:list::]",
			ms, c.version, c.versionCode, p.ID, source),
		"_multirefers": []string{
			"[F:26][s][87][_ai]",
			"[F:26][s][81][_ai]",
			"[F:26][s][75][_ai]",
			"[F:26][s][69][_ai]",
			"[F:26][s][63][_ai]",
		},
		"vipType":         "",
		"fee":             p.Fee,
		"file":            4,
		"rightSource":     0,
		"sourceId":        source,
		"sourcetype":      kind,
		"end":             end,
		"libra_abt":       "",
		"channel":         c.channel,
		"curStartChannel": "",
	}
}

// ncblRecord is one log record: the time in seconds, the action and its
// JSON, apart by U+0001, ending in a line feed.
func ncblRecord(now time.Time, action string, data map[string]any) ([]byte, error) {
	j, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "%d\x01%s\x01%s\n", now.Unix(), action, j), nil
}

// ncblFileName is a log file's name as the client makes it.
func ncblFileName() string {
	a, _ := rand.Int(rand.Reader, big.NewInt(90000))
	var b [4]byte
	rand.Read(b[:])
	return fmt.Sprintf("op_%d_0_%d", a.Int64()+10000, uint64(binary.LittleEndian.Uint32(b[:]))+1)
}

// ncblUpload sends file, and returns nil only if NetEase took it: code 200
// and the file's name among data.successfiles. That it was taken does not
// say it counted: a gzip body was taken and never counted.
func ncblUpload(c ncblContext, file []byte) error {
	name := ncblFileName()
	var boundary [16]byte
	rand.Read(boundary[:])
	b := hex.EncodeToString(boundary[:])
	var body bytes.Buffer
	fmt.Fprintf(&body, "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\nContent-Type: multipart/form-data\r\n\r\n", b, name)
	body.Write(file)
	fmt.Fprintf(&body, "\r\n--%s--\r\n", b)

	var last error
	for _, host := range ncblHosts {
		answer, reached, err := ncblPost(host, b, body.Bytes(), c)
		if !reached {
			// The next host may be.
			last = err
			continue
		}
		if err != nil {
			return err
		}
		var res struct {
			Code int `json:"code"`
			Data struct {
				SuccessFiles []string `json:"successfiles"`
			} `json:"data"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(answer, &res); err != nil {
			return fmt.Errorf("answer not JSON: %q", diagPrefix(answer))
		}
		if res.Code != 200 || !slices.Contains(res.Data.SuccessFiles, name) {
			return fmt.Errorf("not taken: %s", diagPrefix(answer))
		}
		return nil
	}
	return last
}

// ncblPost posts a log file to host, and returns the answer's body; reached
// says whether the host got the file, so it is not sent again elsewhere. An
// answer but HTTP success is an error.
func ncblPost(host, boundary string, body []byte, c ncblContext) (answer []byte, reached bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", host+ncblUploadPath, bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Referer", "https://music.163.com/di")
	req.Header.Set("User-Agent", eapiUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.8")
	// By hand, as the client's: the jar would add the site's.
	req.Header.Set("Cookie", c.meta().cookie())
	start := time.Now()
	res, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		diagReply("NCBL", host, start, nil, nil, err)
		// A time out may come after the file went: only a failure to
		// connect says it did not.
		var timeout net.Error
		return nil, ctx.Err() != nil || errors.As(err, &timeout) && timeout.Timeout(), err
	}
	defer res.Body.Close()
	answer, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
	diagReply("NCBL", host, start, res, nil, err)
	if err != nil {
		return nil, true, err
	}
	if res.StatusCode/100 != 2 {
		return nil, true, fmt.Errorf("http %d: %q", res.StatusCode, diagPrefix(answer))
	}
	return answer, true, nil
}
