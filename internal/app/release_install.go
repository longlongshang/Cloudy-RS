package app

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

var errUpdatesDisabled = errors.New("updates are disabled for this build")

func installForkUpdate(up *releaseUpdate, source string, progress func(int64, int64)) error {
	if runtime.GOOS != "windows" || mygo.IsDev() || isolatedProfile || up.portable.URL == "" {
		return errUpdatesDisabled
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	// Stage on the same volume as the app so renames cannot turn into copies.
	work, err := os.MkdirTemp(filepath.Dir(exe), ".cloudy-update-")
	if err != nil {
		return fmt.Errorf("无法写入安装目录：%w", err)
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, "update.zip")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := downloadReleaseArchive(ctx, githubUpdateClient, up.portable, updatePackageSources(source), archive, progress); err != nil {
		return err
	}
	stage := filepath.Join(work, "app")
	if err := extractReleaseArchive(archive, stage); err != nil {
		return err
	}
	if err := verifyReleaseExecutable(filepath.Join(stage, "Cloudy.exe"), up.Version); err != nil {
		return err
	}
	if err := replaceReleaseFiles(stage, exe); err != nil {
		return err
	}
	recordInstalledUpdate(exe, up.Version)
	return nil
}

// extractReleaseArchive accepts the portable package's file layout. No
// archive entry may address settings, user content, or paths outside stage.
func extractReleaseArchive(archive, stage string) error {
	z, err := zip.OpenReader(archive)
	if err != nil && (z == nil || !errors.Is(err, zip.ErrInsecurePath)) {
		return err
	}
	defer z.Close()
	const maxUnpacked = 512 << 20
	var unpacked uint64
	seen := make(map[string]bool)
	for _, file := range z.File {
		// PowerShell's Compress-Archive writes Windows separators. Localize
		// and the payload allowlist below still reject every escaping path.
		name := strings.ReplaceAll(file.Name, `\`, "/")
		if name == "fonts/" && file.FileInfo().IsDir() {
			continue
		}
		local, err := filepath.Localize(name)
		font, isFont := strings.CutPrefix(name, "fonts/")
		isFont = isFont && !strings.Contains(font, "/") && (strings.HasSuffix(font, ".ttf") || strings.HasSuffix(font, ".otf") || font == "OFL.txt")
		key := strings.ToLower(name)
		if err != nil || (!isFont && name != "Cloudy.exe" && name != "icon.png" && name != "LICENSE") ||
			!file.Mode().IsRegular() || seen[key] || file.UncompressedSize64 > maxUnpacked-unpacked {
			return fmt.Errorf("更新包包含无效文件 %q", name)
		}
		seen[key] = true
		unpacked += file.UncompressedSize64
		if err := extractReleaseFile(file, filepath.Join(stage, local)); err != nil {
			return err
		}
	}
	if !seen["cloudy.exe"] || !seen["icon.png"] || !seen["fonts/lxgwwenkai-regular.ttf"] {
		return errors.New("更新包缺少 Cloudy.exe、图标或字体")
	}
	return nil
}

func extractReleaseFile(entry *zip.File, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	in, err := entry.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	got, err := io.Copy(out, io.LimitReader(in, int64(entry.UncompressedSize64)+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && uint64(got) != entry.UncompressedSize64 {
		return fmt.Errorf("更新包内的文件大小不符：%s", entry.Name)
	}
	return err
}

// replaceReleaseFiles only moves the packaged files into place. As in MyGo's
// updater, Windows lets the running executable be renamed and removes the
// old copy at the next launch. Install the executable last and undo changes
// if any rename fails, leaving unrelated files beside the app in place.
func replaceReleaseFiles(stage, exe string) (err error) {
	dir := filepath.Dir(exe)
	fonts := filepath.Join(dir, "fonts")
	entries, err := os.ReadDir(filepath.Join(stage, "fonts"))
	if err != nil {
		return err
	}
	if stat, err := os.Lstat(fonts); err == nil {
		if !stat.IsDir() || stat.Mode()&os.ModeSymlink != 0 {
			return errors.New("安装目录中的 fonts 不是普通文件夹")
		}
		if real, err := filepath.EvalSymlinks(fonts); err != nil || !strings.EqualFold(real, fonts) {
			return errors.New("安装目录中的 fonts 不在当前程序目录中")
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(fonts, 0o755); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				_ = os.Remove(fonts) // Only if the directory we created is empty.
			}
		}()
	} else {
		return err
	}
	paths := []string{"icon.png", "LICENSE"}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return fmt.Errorf("更新字体资源不是普通文件：%s", entry.Name())
		}
		paths = append(paths, filepath.Join("fonts", entry.Name()))
	}
	paths = append(paths, "Cloudy.exe")

	type movedFile struct {
		src, dst, backup string
		installed        bool
	}
	var moves []movedFile
	stamp := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	defer func() {
		if err == nil {
			for _, move := range moves {
				if move.backup != "" {
					if err := os.Remove(move.backup); err != nil {
						// MyGo clears these at the next launch. Only mark a
						// backup for cleanup after the whole swap succeeded.
						_ = renameRetrying(move.backup, filepath.Join(dir, "."+filepath.Base(move.dst)+".old-"+stamp))
					}
				}
			}
			return
		}
		for i := len(moves) - 1; i >= 0; i-- {
			move := moves[i]
			if move.installed {
				err = errors.Join(err, renameRetrying(move.dst, move.src))
			}
			if move.backup != "" {
				err = errors.Join(err, renameRetrying(move.backup, move.dst))
			}
		}
	}()
	for _, name := range paths {
		file := movedFile{src: filepath.Join(stage, name), dst: filepath.Join(dir, name)}
		if name == "Cloudy.exe" {
			file.dst = exe // A user may have renamed the portable executable.
		}
		if _, err := os.Lstat(file.src); name == "LICENSE" && errors.Is(err, fs.ErrNotExist) {
			continue // Older portable ZIPs did not package the license file.
		} else if err != nil {
			return err
		}
		if stat, err := os.Lstat(file.dst); err == nil {
			if !stat.Mode().IsRegular() {
				return fmt.Errorf("安装目录中的 %s 不是普通文件", name)
			}
			file.backup = filepath.Join(dir, "."+filepath.Base(file.dst)+".cloudy-rollback-"+stamp)
			if err := renameRetrying(file.dst, file.backup); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		moves = append(moves, file)
		if err := renameRetrying(file.src, file.dst); err != nil {
			return err
		}
		moves[len(moves)-1].installed = true
	}
	return nil
}
