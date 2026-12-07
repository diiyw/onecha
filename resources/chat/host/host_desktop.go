//go:build !android && !ios

package host

func nativeAvailable() bool { return false }
