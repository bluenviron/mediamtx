//go:build !unix && !windows

package dashboard

func cpuSeconds() float64 { return -1 }
