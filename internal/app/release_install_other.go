//go:build !windows

package app

func verifyReleaseExecutable(path, version string) error { return errUpdatesDisabled }

func recordInstalledUpdate(exe, version string) {}
