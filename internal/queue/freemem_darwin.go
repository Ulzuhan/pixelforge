package queue

import (
	"os"
	"syscall"
)

// freeMemory is os.freemem() on macOS (development only): free pages times
// the page size.
func freeMemory() float64 {
	pages, err := syscall.SysctlUint32("vm.page_free_count")
	if err != nil {
		return 0
	}
	return float64(pages) * float64(os.Getpagesize())
}
