package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	updateRepo        = "longlongshang/cloudy"
	updateReleasePage = "https://github.com/" + updateRepo + "/releases"
	updateReleaseAPI  = "https://api.github.com/repos/" + updateRepo + "/releases"
	lyricsTagSuffix   = "-apple-lyrics"
	maxUpdateArchive  = 256 << 20
)

var (
	// Earlier stable packages can still contain the upstream updater. A
	// channel switch must not reinstall them over a build using this feed.
	firstForkUpdateVersion = updateVersion{parts: [4]uint16{1, 4, 6, 1}}
	updateVersionPattern   = regexp.MustCompile(`^([0-9]{1,5}(?:\.[0-9]{1,5}){2,3})(?:-preview\.([1-9][0-9]*))?$`)
	assetRevisionPattern   = regexp.MustCompile(`^-r([0-9]+)$`)
	githubUpdateClient     = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 ||
			via[0].URL.Host == "api.github.com" && req.URL.Host != "api.github.com" {
			return errors.New("unexpected update redirect")
		}
		return nil
	}}
)

// The product suffix is part of the Git tag, not the running version. A
// missing fourth Windows version component sorts the same as zero.
type updateVersion struct {
	parts   [4]uint16
	preview uint32 // zero for a stable version
}

func parseUpdateVersion(text string) (updateVersion, bool) {
	var version updateVersion
	text = strings.TrimSuffix(strings.TrimPrefix(text, "v"), lyricsTagSuffix)
	m := updateVersionPattern.FindStringSubmatch(text)
	if m == nil {
		return version, false
	}
	for i, part := range strings.Split(m[1], ".") {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return version, false
		}
		version.parts[i] = uint16(n)
	}
	if m[2] != "" {
		n, err := strconv.ParseUint(m[2], 10, 32)
		if err != nil {
			return version, false
		}
		version.preview = uint32(n)
	}
	return version, true
}

func (v updateVersion) compare(other updateVersion) int {
	if rank := slices.Compare(v.parts[:], other.parts[:]); rank != 0 {
		return rank
	}
	if v.preview == 0 || other.preview == 0 {
		return cmp.Compare(other.preview, v.preview)
	}
	return cmp.Compare(v.preview, other.preview)
}

type updateQuery struct {
	current, arch        string
	previews, allowOlder bool
}

type releaseUpdate struct {
	Version, Notes      string
	Date                time.Time
	Older               bool
	tag                 string
	portable, installer releaseAsset
}

func (up *releaseUpdate) page() string {
	return updateReleasePage + "/tag/" + up.tag
}

type githubRelease struct {
	Tag        string         `json:"tag_name"`
	Notes      string         `json:"body"`
	Date       time.Time      `json:"published_at"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

func (asset releaseAsset) checksum() ([]byte, bool) {
	digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
	if !ok || len(digest) != sha256.Size*2 {
		return nil, false
	}
	sum, err := hex.DecodeString(digest)
	return sum, err == nil
}

// Releases are read from GitHub itself. A mirror may carry the archive later,
// but it never decides which bytes the app is allowed to install.
func readReleaseJSON(ctx context.Context, client *http.Client, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub Releases: %s", res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(dst)
}

// findReleaseUpdate picks by version, since GitHub lists by date and a
// publisher can make an older release latest. Only the fork's tag convention
// and releases with an uploaded package for this architecture are eligible.
func findReleaseUpdate(ctx context.Context, client *http.Client, query updateQuery) (*releaseUpdate, error) {
	current, ok := parseUpdateVersion(query.current)
	if !ok {
		return nil, errUpdatesDisabled
	}
	var best *releaseUpdate
	var bestVersion updateVersion
	const perPage = 100
	for page := 1; ; page++ {
		var releases []githubRelease
		if err := readReleaseJSON(ctx, client, fmt.Sprintf("%s?per_page=%d&page=%d", updateReleaseAPI, perPage, page), &releases); err != nil {
			return nil, err
		}
		for _, release := range releases {
			if release.Draft || !strings.HasPrefix(release.Tag, "v") || !strings.HasSuffix(release.Tag, lyricsTagSuffix) {
				continue
			}
			version, ok := parseUpdateVersion(release.Tag)
			preview := version.preview != 0
			if !ok || preview != release.Prerelease || preview && !query.previews {
				continue
			}
			order := version.compare(current)
			if order == 0 || order < 0 && (!query.allowOlder || version.compare(firstForkUpdateVersion) < 0) ||
				best != nil && version.compare(bestVersion) <= 0 {
				continue
			}
			label := strings.TrimSuffix(release.Tag[1:], lyricsTagSuffix)
			portable := selectReleaseAsset(release, "cloudy-"+label+lyricsTagSuffix+"-windows-"+query.arch+"-portable", ".zip")
			installer := selectReleaseAsset(release, "cloudy-setup-"+label+lyricsTagSuffix+"-"+query.arch, ".exe")
			if portable.URL != "" || installer.URL != "" {
				best = &releaseUpdate{Version: label, Notes: release.Notes, Date: release.Date, Older: order < 0, tag: release.Tag,
					portable: portable, installer: installer}
				bestVersion = version
			}
		}
		if len(releases) < perPage {
			return best, nil
		}
	}
}

func selectReleaseAsset(release githubRelease, stem, ext string) releaseAsset {
	var best releaseAsset
	var revision int64 = -1
	for _, asset := range release.Assets {
		if asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maxUpdateArchive ||
			!strings.HasPrefix(asset.Name, stem) || !strings.HasSuffix(asset.Name, ext) {
			continue
		}
		var r int64
		if suffix := strings.TrimSuffix(strings.TrimPrefix(asset.Name, stem), ext); suffix != "" {
			m := assetRevisionPattern.FindStringSubmatch(suffix)
			if m == nil {
				continue
			}
			var err error
			r, err = strconv.ParseInt(m[1], 10, 32)
			if err != nil {
				continue
			}
		}
		if asset.URL != updateReleasePage+"/download/"+release.Tag+"/"+asset.Name {
			continue
		}
		if _, ok := asset.checksum(); ext == ".zip" && !ok {
			continue
		}
		if r > revision {
			best, revision = asset, r
		}
	}
	return best
}

// downloadReleaseArchive limits every attempt to the size GitHub reported
// and removes partial or unverified bytes before trying another source.
func downloadReleaseArchive(ctx context.Context, client *http.Client, asset releaseAsset, sources []string, path string, progress func(int64, int64)) error {
	want, ok := asset.checksum()
	if !ok || asset.Size <= 0 || asset.Size > maxUpdateArchive {
		return errors.New("更新包缺少有效的 GitHub 校验信息")
	}
	err := errors.New("没有可用的下载源")
	for _, source := range sources {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		attempt, cancel := context.WithTimeout(ctx, 3*time.Minute)
		err = fetchReleaseArchive(attempt, client, source+asset.URL, asset.Size, want, path, progress)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

func fetchReleaseArchive(ctx context.Context, client *http.Client, url string, size int64, want []byte, path string, progress func(int64, int64)) error {
	if progress != nil {
		progress(0, size)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新包：%s", res.Status)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	verified := false
	defer func() {
		f.Close()
		if !verified {
			os.Remove(path)
		}
	}()
	hash := sha256.New()
	w := &releaseProgress{Writer: io.MultiWriter(f, hash), size: size, report: progress}
	got, err := io.Copy(w, io.LimitReader(res.Body, size+1))
	if err != nil {
		return err
	}
	if got != size || !slices.Equal(hash.Sum(nil), want) {
		return errors.New("更新包大小或 SHA-256 与 GitHub 记录不一致")
	}
	if err := f.Close(); err != nil {
		return err
	}
	verified = true
	return nil
}

type releaseProgress struct {
	io.Writer
	got, size int64
	last      time.Time
	report    func(int64, int64)
}

func (p *releaseProgress) Write(b []byte) (int, error) {
	n, err := p.Writer.Write(b)
	p.got += int64(n)
	if p.report != nil && (p.got >= p.size || time.Since(p.last) >= 100*time.Millisecond) {
		p.last = time.Now()
		p.report(min(p.got, p.size), p.size)
	}
	return n, err
}
