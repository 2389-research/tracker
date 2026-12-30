// ABOUTME: Small graph-attribute readers moved out of the root tracker package
// ABOUTME: (#450). Absent, unparseable, or non-positive values yield 0/false.
package attrs

import (
	"strconv"
	"time"
)

// PositiveInt returns the positive int value of m[key], or 0 when absent,
// unparseable, or non-positive (leaving the caller's field unchanged).
func PositiveInt(m map[string]string, key string) int {
	if v, ok := m[key]; ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// PositiveDuration returns the positive duration value of m[key], or 0 when
// absent, unparseable, or non-positive.
func PositiveDuration(m map[string]string, key string) time.Duration {
	if v, ok := m[key]; ok {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 0
}

// Bool returns the parsed bool value of m[key], or false when absent or
// unparseable (malformed values stay default-off, never mis-enabled).
func Bool(m map[string]string, key string) bool {
	if v, ok := m[key]; ok {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return false
}
