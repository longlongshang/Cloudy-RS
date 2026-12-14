package app

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type updateRoundTrip func(*http.Request) (*http.Response, error)

func (f updateRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func updateTestClient(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	local, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := server.Client()
	transport := client.Transport
	client.Transport = updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		req := r.Clone(r.Context())
		req.Host = r.URL.Host
		req.URL.Scheme, req.URL.Host = local.Scheme, local.Host
		return transport.RoundTrip(req)
	})
	return client
}

// The newest matching stable release wins by numeric version, even with the fork suffix and out-of-order GitHub results.
func TestForkReleaseChannelsAndAssets(t *testing.T) {
	const digest = "sha256:d2cffd5059a35eddfa2ca50c521dbf9704b37e492fa2faf875d6294a585e4b46"
	githubRelease := func(version string, preview, draft bool, names ...string) map[string]any {
		tag := "v" + version + "-apple-lyrics"
		assets := make([]map[string]any, 0, len(names))
		for _, name := range names {
			assets = append(assets, map[string]any{
				"name": name, "state": "uploaded", "size": 100, "digest": digest,
				"browser_download_url": "https://github.com/longlongshang/cloudy/releases/download/" + tag + "/" + name,
			})
		}
		return map[string]any{"tag_name": tag, "draft": draft, "prerelease": preview, "assets": assets, "body": "- Release notes", "published_at": "2026-12-06T00:00:00Z"}
	}
	releases := []map[string]any{
		githubRelease("1.4.2", false, false, "cloudy-1.4.2-apple-lyrics-windows-amd64-portable.zip"),
		githubRelease("2.1.0-preview.2", true, false, "cloudy-2.1.0-preview.2-apple-lyrics-windows-amd64-portable.zip"),
		githubRelease("9.0.0", false, true, "cloudy-9.0.0-apple-lyrics-windows-amd64-portable.zip"),
		githubRelease("2.0.0", true, false, "cloudy-2.0.0-apple-lyrics-windows-amd64-portable.zip"),
		githubRelease("1.4.3", false, false, "cloudy-1.4.3-apple-lyrics-windows-amd64-portable.zip"),
		githubRelease("1.4.10.1", false, false,
			"cloudy-1.4.10.1-apple-lyrics-windows-arm64-portable.zip", "cloudy-1.4.10.1-apple-lyrics-windows-amd64-portable.zip",
			"cloudy-1.4.10.1-apple-lyrics-windows-amd64-portable-r10.zip", "cloudy-1.4.10.1-apple-lyrics-windows-amd64-portable-r2.zip",
			"cloudy-setup-1.4.10.1-apple-lyrics-amd64-r2.exe"),
		githubRelease("2.1.0-preview.10", true, false, "cloudy-2.1.0-preview.10-apple-lyrics-windows-amd64-portable.zip"),
	}
	client := updateTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "api.github.com" || r.URL.Path != "/repos/longlongshang/cloudy/releases" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(releases)
	})
	ctx := context.Background()
	stable := updateQuery{current: "v1.4.2-apple-lyrics", arch: "amd64"}
	got, err := findReleaseUpdate(ctx, client, stable)
	if err != nil || got == nil {
		t.Fatalf("find stable release: %v, %v", got, err)
	}
	if got.Version != "1.4.10.1" || got.Older || got.Notes != "- Release notes" || got.Date.IsZero() {
		t.Fatalf("stable release: %+v", got)
	}
	if got.portable.URL != "https://github.com/longlongshang/cloudy/releases/download/v1.4.10.1-apple-lyrics/cloudy-1.4.10.1-apple-lyrics-windows-amd64-portable-r10.zip" ||
		got.installer.Name != "cloudy-setup-1.4.10.1-apple-lyrics-amd64-r2.exe" {
		t.Fatalf("wrong attachments: %v and %v", got.portable, got.installer)
	}
	for _, tc := range []struct {
		query updateQuery
		want  string
		older bool
	}{
		{updateQuery{current: "1.4.10.1", arch: "amd64"}, "", false},
		{updateQuery{current: "1.4.10", arch: "amd64"}, "1.4.10.1", false},
		{updateQuery{current: "1.4.10.1", arch: "amd64", previews: true}, "2.1.0-preview.10", false},
		{updateQuery{current: "2.1.0-preview.10", arch: "amd64"}, "", false},
		{updateQuery{current: "2.1.0-preview.10", arch: "amd64", allowOlder: true}, "1.4.10.1", true},
	} {
		got, err := findReleaseUpdate(ctx, client, tc.query)
		if err != nil || tc.want == "" && got != nil || tc.want != "" && (got == nil || got.Version != tc.want || got.Older != tc.older) {
			t.Errorf("check %+v: got %+v, %v; want %q older=%t", tc.query, got, err, tc.want, tc.older)
		}
	}
}

// Only the repository's verified ZIP may be installed, while its matching EXE can still be offered for manual installation.
func TestForkReleaseInstallerFallback(t *testing.T) {
	client := updateTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v1.4.3-apple-lyrics","assets":[
			{"name":"cloudy-1.4.3-apple-lyrics-windows-amd64-portable.zip","state":"uploaded","size":100,"digest":"sha256:d2cffd5059a35eddfa2ca50c521dbf9704b37e492fa2faf875d6294a585e4b46","browser_download_url":"https://github.com/other/cloudy/releases/download/v1.4.3-apple-lyrics/cloudy-1.4.3-apple-lyrics-windows-amd64-portable.zip"},
			{"name":"cloudy-1.4.3-apple-lyrics-windows-amd64-portable-r2.zip","state":"uploaded","size":100,"digest":null,"browser_download_url":"https://github.com/longlongshang/cloudy/releases/download/v1.4.3-apple-lyrics/cloudy-1.4.3-apple-lyrics-windows-amd64-portable-r2.zip"},
			{"name":"cloudy-setup-1.4.3-apple-lyrics-amd64.exe","state":"uploaded","size":100,"browser_download_url":"https://github.com/longlongshang/cloudy/releases/download/v1.4.3-apple-lyrics/cloudy-setup-1.4.3-apple-lyrics-amd64.exe"}]}]`)
	})
	got, err := findReleaseUpdate(context.Background(), client, updateQuery{current: "1.4.2", arch: "amd64"})
	if err != nil || got == nil || got.Version != "1.4.3" || got.portable.URL != "" || got.installer.URL == "" {
		t.Fatalf("installer-only release: %+v, %v", got, err)
	}
}

// Returning from a preview must not install a historical stable build that still checks upstream.
func TestForkReleaseNoRollbackToUpstreamUpdater(t *testing.T) {
	client := updateTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v1.4.2-apple-lyrics","assets":[
			{"name":"cloudy-1.4.2-apple-lyrics-windows-amd64-portable.zip","state":"uploaded","size":100,"digest":"sha256:d2cffd5059a35eddfa2ca50c521dbf9704b37e492fa2faf875d6294a585e4b46","browser_download_url":"https://github.com/longlongshang/cloudy/releases/download/v1.4.2-apple-lyrics/cloudy-1.4.2-apple-lyrics-windows-amd64-portable.zip"}]}]`)
	})
	got, err := findReleaseUpdate(context.Background(), client, updateQuery{current: "1.4.7-preview.1", arch: "amd64", allowOlder: true})
	if err != nil || got != nil {
		t.Fatalf("offered a stable release before the fork updater: %+v, %v", got, err)
	}
}

// A mirror that changes the archive cannot install it, even if it serves the expected number of bytes.
func TestForkUpdateChecksDigestBeforeExtracting(t *testing.T) {
	const body = "authentic package"
	digest := sha256.Sum256([]byte(body))
	asset := releaseAsset{URL: "https://github.com/longlongshang/cloudy/releases/download/v1.4.3-apple-lyrics/file.zip", Size: int64(len(body)), Digest: "sha256:" + hex.EncodeToString(digest[:])}
	client := updateTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "github.com" {
			fmt.Fprint(w, body)
			return
		}
		fmt.Fprint(w, strings.Repeat("x", len(body)))
	})
	file := filepath.Join(t.TempDir(), "update.zip")
	if err := downloadReleaseArchive(context.Background(), client, asset, []string{"https://mirror.example/"}, file, nil); err == nil {
		t.Fatal("accepted the altered download")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("failed download remained at %s: %v", file, err)
	}
	if err := downloadReleaseArchive(context.Background(), client, asset, []string{"https://mirror.example/", ""}, file, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != body {
		t.Fatalf("saved package: %q, %v", b, err)
	}
}

// Updating a portable folder preserves unrelated files and rejects paths outside the packaged resources.
func TestForkUpdateOnlyReplacesPackagedFiles(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "My Cloudy.exe")
	if err := os.WriteFile(exe, []byte("old app"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte("my settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	fonts := filepath.Join(root, "fonts")
	if err := os.Mkdir(fonts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fonts, "custom.ttf"), []byte("my font"), 0o600); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	makeZip := func(name string, bad bool) string {
		t.Helper()
		file := filepath.Join(work, name)
		out, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		archive := zip.NewWriter(out)
		for path, value := range map[string]string{
			"Cloudy.exe": "new app", "icon.png": "icon", `fonts\LXGWWenKai-Regular.ttf`: "font", "LICENSE": "license",
		} {
			w, err := archive.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, value); err != nil {
				t.Fatal(err)
			}
		}
		if bad {
			if _, err := archive.Create(`fonts\..\settings.json`); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		return file
	}
	if err := extractReleaseArchive(makeZip("bad.zip", true), t.TempDir()); err == nil {
		t.Fatal("accepted a path outside the payload")
	}
	stage := t.TempDir()
	if err := extractReleaseArchive(makeZip("good.zip", false), stage); err != nil {
		t.Fatal(err)
	}
	if err := replaceReleaseFiles(stage, exe); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"My Cloudy.exe": "new app", "settings.json": "my settings", "fonts/LXGWWenKai-Regular.ttf": "font", "fonts/custom.ttf": "my font"} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != want {
			t.Errorf("%s: %q, %v; want %q", name, b, err, want)
		}
	}
}

// An interrupted swap puts back files already moved and leaves the old executable available.
func TestForkUpdateRestoresFilesOnSwapFailure(t *testing.T) {
	root, stage := t.TempDir(), t.TempDir()
	for _, file := range []struct{ dir, name, body string }{
		{root, "Cloudy.exe", "old app"}, {root, "icon.png", "old icon"},
		{stage, "icon.png", "new icon"},
	} {
		if err := os.WriteFile(filepath.Join(file.dir, file.name), []byte(file.body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(stage, "fonts"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The final source is gone by the time the swap gets to it.
	if err := replaceReleaseFiles(stage, filepath.Join(root, "Cloudy.exe")); err == nil {
		t.Fatal("accepted a partial swap")
	}
	for name, want := range map[string]string{"Cloudy.exe": "old app", "icon.png": "old icon"} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != want {
			t.Errorf("%s after failed update: %q, %v", name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "fonts")); !os.IsNotExist(err) {
		t.Errorf("new fonts left behind after failed swap: %v", err)
	}
}
