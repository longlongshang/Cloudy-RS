//go:build !windows

package app

// keyHolder is who holds the global keys Cloudy could not register: not
// known here.
func keyHolder() string { return "" }
