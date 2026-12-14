package app

import (
	"debug/pe"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const updateAppID = "io.github.nya-owo.cloud-nya"

// A correctly named asset can still contain a build for another platform or
// version. Check its PE architecture and MyGo's version resource before swap.
func verifyReleaseExecutable(path, version string) error {
	f, err := pe.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	machine := map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64}[runtime.GOARCH]
	if machine == 0 || f.Machine != machine {
		return errors.New("更新包的程序架构不匹配")
	}
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 || size > 1<<20 {
		return errors.New("更新包的程序缺少有效的版本资源")
	}
	info := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&info[0])); err != nil {
		return err
	}
	var translations *[2]uint16
	var length uint32
	buf := unsafe.Pointer(&info[0])
	if err := windows.VerQueryValue(buf, `\VarFileInfo\Translation`, unsafe.Pointer(&translations), &length); err != nil || translations == nil || length < 4 {
		return errors.New("更新包的程序缺少版本语言信息")
	}
	key := fmt.Sprintf(`\StringFileInfo\%04x%04x\`, translations[0], translations[1])
	if queryVersionString(buf, key+"MyGoIdentifier") != updateAppID ||
		queryVersionString(buf, key+"ProductVersion") != version {
		return errors.New("更新包的程序标识或版本与发布标签不一致")
	}
	runtime.KeepAlive(info)
	return nil
}

// A portable copy has no registration of its own. Only the matching NSIS
// installation gets its version in Windows Settings refreshed.
func recordInstalledUpdate(exe, version string) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\`+updateAppID,
		registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return
	}
	defer key.Close()
	icon, _, err := key.GetStringValue("DisplayIcon")
	if err != nil || !filepath.IsAbs(icon) {
		return
	}
	if registered, err := filepath.EvalSymlinks(icon); err == nil && strings.EqualFold(exe, registered) {
		if err := key.SetStringValue("DisplayVersion", version); err != nil {
			log.Printf("update: Windows installed version: %v", err)
		}
	}
}

func queryVersionString(buf unsafe.Pointer, key string) string {
	var text *uint16
	var length uint32
	if err := windows.VerQueryValue(buf, key, unsafe.Pointer(&text), &length); err != nil || text == nil || length == 0 || length > 4096 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(text, length))
}
