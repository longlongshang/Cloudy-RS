package netease

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"time"
)

// Listen is one play of NetEase's full play record: what its app shows
// under 听歌足迹, 规则, 查看完整听歌设备记录. Every play on every device is
// one, kept about three months, the latest first.
type Listen struct {
	Track Track
	At    time.Time
	// Device is the name the listener's device goes by (a phone's own
	// name, a computer's user…), DeviceID tells devices apart, and Kind is
	// what it is, from NetEase's picture of it: "phone", "pc" or "".
	Device   string
	DeviceID string
	Kind     string
	// Effective is whether it was heard 30 seconds or more, as NetEase
	// counts a play.
	Effective bool
}

// listenKinds is what NetEase's pictures of devices show, by the name of
// the picture: a phone, a computer, and a question mark, for a device it
// does not know.
var listenKinds = map[string]string{
	"dba964f324f933a592d1d98f1cf6fb13": "phone",
	"30d995cdaf79a559770434df5d8b56aa": "pc",
	"7c9555385e69ce4259b4b832f4f9db02": "",
}

// listenKind is what the device of NetEase's picture icon is.
func listenKind(icon string) string {
	name := strings.TrimSuffix(path.Base(icon), path.Ext(icon))
	return listenKinds[name]
}

// Listens returns a page of the listener's full play record, the latest
// first, from before cursor ("" for the latest), and the cursor of the
// page after it, "" when there are no more.
func Listens(cursor string, size int) ([]Listen, string, error) {
	page, _ := json.Marshal(map[string]any{"size": size, "cursor": cursor})
	var res struct {
		Code int `json:"code"`
		Data struct {
			Page struct {
				Cursor json.RawMessage `json:"cursor"`
				More   bool            `json:"more"`
			} `json:"page"`
			Records []struct {
				SongID     int64  `json:"songId"`
				PlayTime   int64  `json:"playTime"`
				DeviceName string `json:"deviceName"`
				DeviceID   string `json:"deviceId"`
				OsIcon     string `json:"osIcon"`
				Effective  bool   `json:"effective"`
				SongData   *Track `json:"songData"`
			} `json:"records"`
		} `json:"data"`
	}
	err := eapiPost("/api/realtime/song/play/record/history/list", map[string]any{
		"page": string(page), "songId": 0, "artistId": 0, "filterStartTime": "",
	}, &res)
	if err != nil {
		return nil, "", err
	}
	out := make([]Listen, 0, len(res.Data.Records))
	for _, r := range res.Data.Records {
		t := Track{ID: r.SongID}
		if r.SongData != nil {
			t = *r.SongData
		}
		if t.ID == 0 {
			t.ID = r.SongID
		}
		out = append(out, Listen{
			Track:     t,
			At:        time.Unix(r.PlayTime, 0),
			Device:    r.DeviceName,
			DeviceID:  r.DeviceID,
			Kind:      listenKind(r.OsIcon),
			Effective: r.Effective,
		})
	}
	next := ""
	if res.Data.Page.More {
		next = strings.Trim(string(res.Data.Page.Cursor), `"`)
		if _, err := strconv.ParseInt(next, 10, 64); err != nil {
			next = ""
		}
	}
	return out, next, nil
}
