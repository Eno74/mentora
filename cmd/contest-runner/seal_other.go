//go:build !linux

package main

// seal does nothing off Linux: the runner runs on Linux, and other systems
// only build the code.
func seal() error { return nil }
