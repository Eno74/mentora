//go:build !linux

package extract

// limitResources does nothing off Linux: the service runs on Linux, and other
// systems only build and test the code. The parent's time limit still applies.
func limitResources() {}
