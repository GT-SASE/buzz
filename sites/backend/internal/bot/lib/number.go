package lib

import "math"

// AsInt reads a decoded JSON number that holds a whole number. Discord sends
// types, positions and flags as integers, so anything else is refused where the
// TypeScript, which has one number type, would have kept it.
func AsInt(v any) (int, bool) {
	number, ok := v.(float64)
	if !ok || number != math.Trunc(number) || math.Abs(number) > 1<<53 {
		return 0, false
	}
	return int(number), true
}

// HasFlag says whether a decoded JSON number has every bit of flag set. Like
// JavaScript's & operator it looks at the low 32 bits of the number cut to a
// whole number.
func HasFlag(v any, flag int) bool {
	number, ok := v.(float64)
	if !ok {
		return false
	}
	low := int64(math.Mod(math.Trunc(number), 1<<32))
	return low&int64(flag) == int64(flag)
}
