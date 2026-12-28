package dashboard

import "golang.org/x/sys/windows"

func cpuSeconds() float64 {
	var start, end, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &start, &end, &kernel, &user); err != nil {
		return -1
	}
	ticks := func(t windows.Filetime) uint64 {
		return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime)
	}
	return float64(ticks(kernel)+ticks(user)) / 1e7
}
