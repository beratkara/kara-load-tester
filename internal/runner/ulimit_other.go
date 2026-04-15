//go:build !linux && !darwin

package runner

func raiseFileLimit(n uint64) {}
