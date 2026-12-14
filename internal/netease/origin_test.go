package netease

import (
	"encoding/json"
	"testing"
)

// A cover names the song it is of where NetEase knows it, as search and
// details say: RyaVocal's 「晴天」 is of Jay Chou's, Lucky小爱's doesn't say
// (2026-12-09, #484).
func TestCoversNameTheirOriginal(t *testing.T) {
	var songs []Track
	err := json.Unmarshal([]byte(`[
		{"id":2668397359,"name":"晴天 (原唱 周杰伦)","originCoverType":2,
		 "originSongSimpleData":{"songId":186016,"name":"晴天","artists":[{"id":6452,"name":"周杰伦"}]}},
		{"id":3465688742,"name":"晴天","originCoverType":2,"originSongSimpleData":null}
	]`), &songs)
	if err != nil {
		t.Fatal(err)
	}
	if songs[0].Origin == nil || songs[0].Origin.ID != 186016 {
		t.Errorf("RyaVocal's is of %+v", songs[0].Origin)
	}
	if songs[1].Origin != nil {
		t.Errorf("Lucky小爱's is of %+v", songs[1].Origin)
	}
}
