//go:build linux || darwin

package runner

import "syscall"

func raiseFileLimit(n uint64) {
	var rLimit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rLimit); err != nil {
		return
	}
	if rLimit.Cur >= n {
		return
	}
	want := n
	if rLimit.Max > 0 && want > rLimit.Max {
		want = rLimit.Max
	}
	rLimit.Cur = want
	syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rLimit) //nolint:errcheck
}
