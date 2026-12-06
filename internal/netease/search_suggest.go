package netease

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"
)

const suggestArtistTimeout = 800 * time.Millisecond

// Suggestions are what a search may be after, as its query is typed, in
// the order their kinds are shown. It suggests no users or podcasts.
type Suggestions struct {
	Songs     []Track
	Artists   []Artist
	Albums    []AlbumProfile
	Playlists []Playlist
	Order     []string // "songs", "artists", "albums" and "playlists"
}

// SearchSuggest returns what a search for query may be after.
func SearchSuggest(query string) (Suggestions, error) {
	var res struct {
		Result struct {
			Songs   []legacyTrack `json:"songs"`
			Artists []Artist      `json:"artists"`
			Albums  []struct {
				AlbumProfile
				Artist Artist `json:"artist"` // a suggested album has the one
			} `json:"albums"`
			Playlists []Playlist `json:"playlists"`
			Order     []string   `json:"order"`
		} `json:"result"`
	}
	if err := get("/api/search/suggest/web", url.Values{"s": {query}}, &res); err != nil {
		return Suggestions{}, err
	}
	r := res.Result
	s := Suggestions{Playlists: r.Playlists, Order: r.Order}
	for _, t := range r.Songs {
		s.Songs = append(s.Songs, t.track())
	}
	for _, al := range r.Albums {
		al.Artists = []Artist{al.Artist}
		s.Albums = append(s.Albums, al.AlbumProfile)
	}
	s.Artists = slices.DeleteFunc(r.Artists, func(ar Artist) bool { return !usableArtistSuggestion(ar) })
	if len(s.Artists) == 0 {
		// The web suggestions can have songs and albums but miss their artist.
		// A short search for the same query can find the artist without
		// holding up the other suggestions for a full request timeout.
		ctx, cancel := context.WithTimeout(context.Background(), suggestArtistTimeout)
		defer cancel()
		page, err := searchPageContext(ctx, query, SearchArtists, 3, 0)
		if err == nil {
			for _, ar := range page.Artists {
				if usableArtistSuggestion(ar.Artist) {
					s.Artists = []Artist{ar.Artist}
					s.Order = append([]string{"artists"}, s.Order...)
					break
				}
			}
		}
	}
	return s, nil
}

func usableArtistSuggestion(ar Artist) bool {
	return ar.ID > 0 && strings.TrimSpace(ar.Name) != ""
}
