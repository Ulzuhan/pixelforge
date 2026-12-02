//go:build !linux && !darwin

package queue

import "math"

// freeMemory has no source on this system: the host check never refuses.
func freeMemory() float64 { return math.MaxFloat64 }
