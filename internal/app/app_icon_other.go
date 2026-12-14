//go:build !windows

package app

// canSetShortcutIcon tells whether the shortcuts take the icon chosen:
// only Windows' taskbar shows a shortcut's icon over the window's.
const canSetShortcutIcon = false

func setShortcutIcon([]byte) error { return nil }
