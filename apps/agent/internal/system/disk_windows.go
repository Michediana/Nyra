package system

import "math"

// FreeBytes: su Windows le installazioni sono solo simulate.
func FreeBytes(string) (int64, error) { return math.MaxInt64, nil }
