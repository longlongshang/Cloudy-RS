package speech

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The ONNX Runtime captions download with sherpa-onnx is the one smart
// transitions run their models on (internal/automix): one copy on disk,
// whichever downloads it first, and deleted only when neither uses it.

// runtimeFiles are this platform's libraries of ONNX Runtime alone.
func runtimeFiles() []nativeFile {
	var out []nativeFile
	for _, f := range libFiles[platform()] {
		if strings.Contains(f.name, "onnxruntime") {
			out = append(out, f)
		}
	}
	return out
}

// RuntimeAvailable reports whether there is an ONNX Runtime for this
// platform.
func RuntimeAvailable() bool { return len(runtimeFiles()) > 0 }

// RuntimeSize is how many bytes DownloadRuntime downloads, at most.
func RuntimeSize() int64 {
	var n int64
	for _, f := range runtimeFiles() {
		n += f.gzSize
	}
	return n
}

// RuntimeInstalled reports whether the runtime is in root, whole.
func RuntimeInstalled(root string) bool {
	fs := runtimeFiles()
	for _, f := range fs {
		info, err := os.Stat(filepath.Join(libDir(root), f.name))
		if err != nil || info.Size() != f.size {
			return false
		}
	}
	return len(fs) > 0
}

// Runtime returns the path of the runtime's library in root, once it is
// checked to be the one downloaded: it runs with what the app may reach.
func Runtime(root string) (string, error) {
	_, name := libNames()
	for _, f := range runtimeFiles() {
		if digest(filepath.Join(libDir(root), f.name)) != f.sha256 {
			return "", fmt.Errorf("speech: %s is not the one downloaded", f.name)
		}
	}
	if !RuntimeAvailable() {
		return "", ErrUnavailable
	}
	return filepath.Join(libDir(root), name), nil
}

// DownloadRuntime downloads the runtime into root, unless it is there.
func DownloadRuntime(ctx context.Context, root string, progress func(done, total int64)) error {
	if !RuntimeAvailable() {
		return ErrUnavailable
	}
	libs := libDir(root)
	if err := os.MkdirAll(libs, 0o755); err != nil {
		return err
	}
	total := RuntimeSize()
	var before int64
	for _, f := range runtimeFiles() {
		if err := fetchNative(ctx, libs, f, func(n int64) { progress(before+n, total) }); err != nil {
			return err
		}
		before += f.gzSize
		progress(before, total)
	}
	return nil
}

// RemoveRuntime removes the runtime from root.
func RemoveRuntime(root string) error {
	var err error
	for _, f := range runtimeFiles() {
		if e := os.Remove(filepath.Join(libDir(root), f.name)); e != nil && !os.IsNotExist(e) && err == nil {
			err = e
		}
	}
	os.Remove(libDir(root)) // only if it is empty now
	return err
}

// fetchNative downloads f, gzipped, into dir from the first of its
// sources that has it, unless it is there and whole.
func fetchNative(ctx context.Context, dir string, f nativeFile, got func(int64)) error {
	path := filepath.Join(dir, f.name)
	if info, err := os.Stat(path); err == nil && info.Size() == f.size && digest(path) == f.sha256 {
		return nil
	}
	gz := modelFile{path: f.name + ".gz", size: f.gzSize, sha256: f.gzSHA256}
	var err error
	for _, src := range nativeSources {
		err = fetch(ctx, src(f), path+".gz", gz, got)
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return err
	}
	return gunzip(path+".gz", path, f)
}

// A GzipFile is a file a release has gzipped, for other packages to
// download as the libraries are.
type GzipFile struct {
	Name, URL        string
	Size, GzSize     int64
	SHA256, GzSHA256 string
}

// FetchGzip downloads f into dir, from its URL and then the mirrors of
// GitHub the libraries download through, unless it is there and whole.
func FetchGzip(ctx context.Context, dir string, f GzipFile, got func(int64)) error {
	path := filepath.Join(dir, f.Name)
	if info, err := os.Stat(path); err == nil && info.Size() == f.Size && digest(path) == f.SHA256 {
		return nil
	}
	gz := modelFile{path: f.Name + ".gz", size: f.GzSize, sha256: f.GzSHA256}
	var err error
	for _, url := range mirrored(f.URL) {
		err = fetch(ctx, url, path+".gz", gz, got)
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return err
	}
	return gunzip(path+".gz", path, nativeFile{name: f.Name, size: f.Size, sha256: f.SHA256})
}

// mirrored is url, then through the mirrors nativeSources use.
var mirrored = func(url string) []string {
	return []string{url, "https://gh-proxy.com/" + url, "https://ghfast.top/" + url}
}
