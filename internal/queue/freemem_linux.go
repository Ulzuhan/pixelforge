package queue

import "syscall"

// freeMemory is os.freemem() on Linux, for when /proc/meminfo has no
// MemAvailable line: the kernel's free RAM.
func freeMemory() float64 {
	var info syscall.Sysinfo_t
	if syscall.Sysinfo(&info) != nil {
		return 0
	}
	return float64(info.Freeram) * float64(info.Unit)
}
