//go:build !linux

package main

func withFileLock(_ string, fn func() error) error {
	return fn()
}
