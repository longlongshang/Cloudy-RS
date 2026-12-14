// Package songmatch matches a title and artist credit to a NetEase track.
package songmatch

import (
	"context"
	"slices"
	"strings"
	"time"

	"netease-music-mygo/internal/netease"
)

// Query describes the track to find. Artist and Duration may be left empty.
type Query struct {
	Title    string
	Artist   string
	Duration time.Duration
}

// Confidence describes the strength of the best match.
type Confidence int

const (
	NotFound Confidence = iota
	Unsure
	Sure
)

// Match includes the selected track and up to eight ranked alternatives,
// starting with the selected track. Track is nil for NotFound.
type Match struct {
	Query      Query
	Track      *netease.Track
	Confidence Confidence
	Candidates []netease.Track
}

// Search returns up to limit NetEase tracks for the given search terms.
type Search func(query string, limit int) ([]netease.Track, error)

// Details looks up NetEase tracks by ID.
type Details func(ids []int64) ([]netease.Track, error)

const (
	searchLimit    = 30
	candidateLimit = 8

	// The gap keeps exact titles ahead of partial titles after all adjustments.
	exactTitleScore   = 140
	partialTitleScore = 40
	// A credited artist outweighs popularity signals from cover metadata.
	artistBonus = 30
	// Prefer the requested version, or an unmarked recording by default.
	versionBonus   = 18
	versionPenalty = 16
	// Cap cover votes so many uploads cannot overwhelm the artist credit.
	originalVote    = 6
	originalVoteCap = 2
	coverPenalty    = 10
	// Small runtime differences can come from alternate releases of a track.
	durationSlack = 5 * time.Second
	durationScore = 3
	// Duration alone cannot resolve a close race between different artists.
	closeScoreGap = 2 * durationScore
)

// Find searches NetEase and ranks plausible tracks. Details may be nil to
// skip looking up an original missing from search. Each callback controls
// its own request lifetime.
func Find(ctx context.Context, q Query, search Search, details Details) (Match, error) {
	match := Match{Query: q}
	title, versions := titleParts(q.Title)
	if err := ctx.Err(); err != nil {
		return match, err
	}
	if title == "" {
		return match, nil
	}
	artistCredit := splitArtists(q.Artist)
	artists := artistSet(artistCredit)
	query := strings.TrimSpace(widthFold(q.Title))
	terms := []string{query}
	if len(artistCredit) > 0 {
		terms = []string{query + " " + artistCredit[0], query}
	}
	for _, term := range terms {
		if err := ctx.Err(); err != nil {
			return match, err
		}
		tracks, err := search(term, searchLimit)
		if err != nil {
			return match, err
		}
		if err := ctx.Err(); err != nil {
			return match, err
		}
		ranked := rank(ctx, tracks, title, versions, artists, q.Duration, details)
		if err := ctx.Err(); err != nil {
			return match, err
		}
		if len(ranked) == 0 {
			continue
		}
		best := ranked[0]
		match.Track = &best.track
		match.Confidence = Unsure
		if best.exactTitle && best.artistMatch {
			match.Confidence = Sure
			if len(ranked) > 1 && best.score-ranked[1].score <= closeScoreGap &&
				!shareArtist(best.artists, ranked[1].artists) {
				match.Confidence = Unsure
			}
		}
		for _, candidate := range ranked[:min(len(ranked), candidateLimit)] {
			match.Candidates = append(match.Candidates, candidate.track)
		}
		return match, nil
	}
	return match, nil
}

type candidate struct {
	track       netease.Track
	artists     []string
	score       int
	exactTitle  bool
	artistMatch bool
}

func rank(ctx context.Context, tracks []netease.Track, title string, versions version, artists []string, duration time.Duration, details Details) []candidate {
	var ranked []candidate
	seen := make(map[int64]bool)
	votes := make(map[int64]int)
	for _, track := range tracks {
		if seen[track.ID] {
			continue
		}
		seen[track.ID] = true
		c, ok := scoreTrack(track, title, versions, artists, duration)
		if !ok {
			continue
		}
		ranked = append(ranked, c)
		if origin := track.Origin; origin != nil && origin.ID > 0 && origin.ID != track.ID {
			votes[origin.ID]++
		}
	}
	// In a tie, prefer the original whose cover appeared first in search.
	var originalID int64
	for _, c := range ranked {
		if origin := c.track.Origin; origin != nil && votes[origin.ID] > votes[originalID] {
			originalID = origin.ID
		}
	}
	if originalID != 0 && !seen[originalID] && details != nil && ctx.Err() == nil {
		originals, err := details([]int64{originalID})
		if err == nil {
			for _, track := range originals {
				if track.ID != originalID {
					continue
				}
				if c, ok := scoreTrack(track, title, versions, artists, duration); ok {
					ranked = append(ranked, c)
				}
				break
			}
		}
	}
	for i := range ranked {
		ranked[i].score += originalVote * min(votes[ranked[i].track.ID], originalVoteCap)
	}
	slices.SortStableFunc(ranked, func(a, b candidate) int {
		if a.score != b.score {
			return b.score - a.score
		}
		if a.track.Playable() == b.track.Playable() {
			return 0
		}
		if a.track.Playable() {
			return -1
		}
		return 1
	})
	return ranked
}

func scoreTrack(track netease.Track, title string, versions version, artists []string, duration time.Duration) (candidate, bool) {
	name, trackVersions := titleParts(track.Name)
	titleScore := compareTitles(title, name)
	if titleScore == 0 {
		return candidate{}, false
	}
	var credit []string
	for _, artist := range track.Artists {
		credit = append(credit, splitArtists(artist.Name)...)
	}
	trackArtists := artistSet(credit)
	artistMatch := shareArtist(artists, trackArtists)
	score := titleScore
	if artistMatch {
		score += artistBonus
	} else if len(artists) > 0 && track.Origin != nil {
		score -= coverPenalty
	}
	if trackVersions&versions != 0 {
		score += versionBonus
	}
	if trackVersions&^versions != 0 {
		score -= versionPenalty
	}
	if length := track.Length(); duration != 0 && length != 0 {
		if max(length-duration, duration-length) <= durationSlack {
			score += durationScore
		} else {
			score -= durationScore
		}
	}
	return candidate{
		track:       track,
		artists:     trackArtists,
		score:       score,
		exactTitle:  titleScore == exactTitleScore,
		artistMatch: artistMatch,
	}, true
}

func compareTitles(a, b string) int {
	if b == "" {
		return 0
	}
	if a == b {
		return exactTitleScore
	}
	a, b = simplify(a), simplify(b)
	if a == b {
		return exactTitleScore
	}
	if strings.Contains(a, b) || strings.Contains(b, a) {
		return partialTitleScore
	}
	return 0
}
