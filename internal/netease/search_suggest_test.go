package netease

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Song suggestions used to drop the artist when the web endpoint omitted it.
func TestSearchSuggestArtistFallback(t *testing.T) {
	const artistID = 54743836
	const query = "迷星叫"
	const song = `"songs":[{"id":1,"name":"迷星叫"}]`
	const noArtist = `{"code":200,"result":{` + song + `,"order":["songs"]}}`
	const withArtist = `{"code":200,"result":{` + song + `,"artists":[{"id":54743836,"name":"MyGO!!!!!"}],"order":["songs","artists"]}}`
	const invalidArtist = `{"code":200,"result":{` + song + `,"artists":[{"id":0,"name":"MyGO!!!!!"}],"order":["songs","artists"]}}`
	const artistPage = `{"code":200,"result":{"artists":[{"id":0,"name":"Invalid"},{"id":54743836,"name":"MyGO!!!!!"},{"id":2,"name":"Another"}]}}`
	original := httpClient
	t.Cleanup(func() { httpClient = original })
	for _, test := range []struct {
		name, suggested, searched string
		searchErr                 error
		wantSearch, wantArtist    bool
		wantFirst                 string
	}{
		{name: "missing", suggested: noArtist, searched: artistPage, wantSearch: true, wantArtist: true, wantFirst: "artists"},
		{name: "invalid", suggested: invalidArtist, searched: artistPage, wantSearch: true, wantArtist: true, wantFirst: "artists"},
		{name: "already suggested", suggested: withArtist, wantArtist: true, wantFirst: "songs"},
		{name: "no match", suggested: noArtist, searched: `{"code":200,"result":{}}`, wantSearch: true, wantFirst: "songs"},
		{name: "timeout", suggested: noArtist, searchErr: context.DeadlineExceeded, wantSearch: true, wantFirst: "songs"},
	} {
		t.Run(test.name, func(t *testing.T) {
			searchCalls := 0
			httpClient = &http.Client{Transport: browseTransport(func(r *http.Request) (*http.Response, error) {
				params := r.URL.Query()
				if params.Get("s") != query {
					t.Fatalf("searched for %q", params.Get("s"))
				}
				var body string
				switch r.URL.Path {
				case "/api/search/suggest/web":
					body = test.suggested
				case "/api/cloudsearch/pc":
					searchCalls++
					if params.Get("type") != "100" || params.Get("limit") != "3" || params.Get("offset") != "0" {
						t.Fatalf("artist lookup used %v", params)
					}
					if _, ok := r.Context().Deadline(); !ok {
						t.Fatal("artist lookup has no request deadline")
					}
					if test.searchErr != nil {
						return nil, test.searchErr
					}
					body = test.searched
				default:
					t.Fatalf("unexpected request to %s", r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			got, err := SearchSuggest(query)
			if err != nil || len(got.Songs) != 1 || got.Songs[0].Name != query {
				t.Fatalf("lost the song suggestion: %+v, %v", got, err)
			}
			if (searchCalls == 1) != test.wantSearch || searchCalls > 1 {
				t.Fatalf("artist search called %d times, wanted lookup: %v", searchCalls, test.wantSearch)
			}
			if test.wantArtist {
				if len(got.Artists) != 1 || got.Artists[0] != (Artist{ID: artistID, Name: "MyGO!!!!!"}) {
					t.Fatalf("got artists %+v", got.Artists)
				}
			} else if len(got.Artists) != 0 {
				t.Fatalf("got artists %+v without a match", got.Artists)
			}
			if len(got.Order) == 0 || got.Order[0] != test.wantFirst {
				t.Fatalf("got order %v, want %s first", got.Order, test.wantFirst)
			}
		})
	}
}
