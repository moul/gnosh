//go:build darwin

package app

import "golang.org/x/sys/unix"

// procCommandLine reads a process's arguments through sysctl
// kern.procargs2, which answers for the caller's own processes without a
// set-uid helper. ps is set-uid on macOS, and a sandboxed gnosh may not run
// a set-uid program at all, so without this every run looked over.
func procCommandLine(pid int) (string, bool) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", false
	}
	// argc, then the executable path, NUL padding, then the arguments and
	// the environment, each NUL-terminated. The whole buffer is searched:
	// a session id in the environment is not a false match worth a parse.
	return string(raw[4:]), true
}
