package queue

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

var memAvailable = regexp.MustCompile(`(?m)^MemAvailable:\s+(\d+)\s+kB$`)

// Paths read by ReadMemory; variables so tests can point them elsewhere.
var (
	procMeminfo   = "/proc/meminfo"
	cgroupMax     = "/sys/fs/cgroup/memory.max"
	cgroupCurrent = "/sys/fs/cgroup/memory.current"
)

// LimitedForISNet excludes only cgroups at or below the measured failure
// threshold for ISNet. Unknown or unlimited budgets retain all models.
func LimitedForISNet() bool {
	raw, err := os.ReadFile(cgroupMax)
	if err != nil {
		return false
	}
	limit, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	return err == nil && limit > 0 && limit <= 2560*1024*1024
}

// ReadMemory is leerMemoriaDisponible(): the host's MemAvailable must be at
// least minMemMiB and the cgroup's free memory (memory.max −
// memory.current, cgroup v2) at least minCgroupMiB. A threshold of 0 turns
// its check off; a cgroup without a limit ("max") or unreadable is not
// checked.
func ReadMemory(minMemMiB, minCgroupMiB int) Memory {
	const mib = 1024 * 1024
	available := freeMemory() // os.freemem(), when /proc/meminfo says nothing
	if info, err := os.ReadFile(procMeminfo); err == nil {
		if m := memAvailable.FindSubmatch(info); m != nil {
			available = jsstr.Number(string(m[1])) * 1024
		}
	}
	availableMiB := math.Floor(available / mib)

	cgroupFree := math.NaN() // null
	if rawMax, err := os.ReadFile(cgroupMax); err == nil {
		if maxValue := jsstr.Trim(string(rawMax)); maxValue != "max" {
			if rawCur, err := os.ReadFile(cgroupCurrent); err == nil {
				maxBytes := jsstr.Number(maxValue)
				curBytes := jsstr.Number(jsstr.Trim(string(rawCur)))
				if jsstr.IsFinite(maxBytes) && jsstr.IsFinite(curBytes) {
					cgroupFree = math.Max(0, math.Floor((maxBytes-curBytes)/mib))
				}
			}
		}
	}

	var reasons []string
	if minMemMiB > 0 && availableMiB < float64(minMemMiB) {
		reasons = append(reasons, fmt.Sprintf("host MemAvailable %s MiB < %d MiB", jsstr.FormatNumber(availableMiB), minMemMiB))
	}
	if minCgroupMiB > 0 && !math.IsNaN(cgroupFree) && cgroupFree < float64(minCgroupMiB) {
		reasons = append(reasons, fmt.Sprintf("cgroup libre %s MiB < %d MiB", jsstr.FormatNumber(cgroupFree), minCgroupMiB))
	}
	if len(reasons) == 0 {
		return Memory{OK: true}
	}
	reason := strings.Join(reasons, "; ")
	return Memory{OK: false, Reason: &reason}
}
