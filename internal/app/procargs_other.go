//go:build !darwin

package app

// procCommandLine has no reader here; /proc and ps answer instead.
func procCommandLine(int) (string, bool) { return "", false }
