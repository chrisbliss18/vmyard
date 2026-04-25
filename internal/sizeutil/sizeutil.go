// Package sizeutil parses user-friendly size strings.
package sizeutil

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseMemoryMB converts a memory size string to megabytes.
//
// Accepts an optional single-letter suffix, case-insensitive:
//
//	K = KiB (divides by 1024)
//	M = MiB (the default when no suffix is given)
//	G = GiB (multiplies by 1024)
//	T = TiB (multiplies by 1024*1024)
//
// Fractional values are allowed: "0.5G" returns 512. A bare number like
// "4096" is interpreted as MiB, so old integer-MB values keep working.
// The result is rounded down to the nearest whole MiB and must be ≥ 1.
func ParseMemoryMB(s string) (int, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, fmt.Errorf("empty memory value")
	}

	multiplier := 1.0 // default: MiB → already MiB
	last := raw[len(raw)-1]
	if last >= 'A' && last <= 'z' && !(last >= '0' && last <= '9') {
		switch last {
		case 'K', 'k':
			multiplier = 1.0 / 1024.0
		case 'M', 'm':
			multiplier = 1.0
		case 'G', 'g':
			multiplier = 1024.0
		case 'T', 't':
			multiplier = 1024.0 * 1024.0
		default:
			return 0, fmt.Errorf("unknown size suffix %q (use K, M, G, or T)", string(last))
		}
		raw = strings.TrimSpace(raw[:len(raw)-1])
		if raw == "" {
			return 0, fmt.Errorf("missing number before unit")
		}
	}

	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q", raw)
	}
	if n <= 0 {
		return 0, fmt.Errorf("memory must be positive")
	}

	mb := int(n * multiplier)
	if mb < 1 {
		return 0, fmt.Errorf("memory rounds to less than 1 MiB")
	}
	return mb, nil
}
