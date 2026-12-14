package app

import (
	"path/filepath"
	"strings"
)

// holderOf is who, of the programs named, would hold Cloudy's keys: another
// Cloudy before NetEase's player, for it takes Cloudy's own defaults. "" for
// neither. Cloudy's own tools, as cloudy-dev-mcp, hold no keys.
func holderOf(names []string) string {
	netease := false
	for _, n := range names {
		n = strings.ToLower(strings.TrimSuffix(filepath.Base(n), filepath.Ext(n)))
		switch {
		case n == "cloudy" || strings.HasPrefix(n, "cloudy "):
			return "另一个 Cloudy"
		case n == "cloudmusic":
			netease = true
		}
	}
	if netease {
		return "网易云音乐"
	}
	return ""
}
