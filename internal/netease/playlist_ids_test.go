package netease

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type answerWith string

func (s answerWith) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(string(s))), Request: r}, nil
}

// A playlist holding a cloud drive song matched to none of NetEase's lists
// it among its IDs but leaves it out of its count (#534, seen 2026-12-12 on
// a playlist made for the test): its order is still read, that song in it.
// Fewer IDs than the count is an answer cut short.
func TestTrackIDsWithUnmatchedCloudSong(t *testing.T) {
	old := httpClient.Transport
	defer func() { httpClient.Transport = old }()

	httpClient.Transport = answerWith(`{"code":200,"playlist":{"id":7,"trackCount":3,"trackIds":[{"id":1},{"id":3460682747},{"id":2},{"id":3}]}}`)
	ids, err := trackIDs(7)
	if err != nil || len(ids) != 4 || ids[1] != 3460682747 {
		t.Fatalf("with an unmatched cloud song: %v %v", ids, err)
	}

	httpClient.Transport = answerWith(`{"code":200,"playlist":{"id":7,"trackCount":5,"trackIds":[{"id":1},{"id":2}]}}`)
	if ids, err := trackIDs(7); err == nil {
		t.Fatalf("cut short, read as %v", ids)
	}
}
