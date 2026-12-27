// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package decimal_test

import (
	"internal/bid"
	. "internal/decimal"
	"testing"
)

// TestCompose128ExactPath compares compose128 with its general path,
// ComposeGeneral128, in every rounding direction: coefficients up to
// MaxCoeff128 and past it, zeros, and exponents at, inside and beyond the
// edges of the format's range.
func TestCompose128ExactPath(t *testing.T) {
	seed := uint64(0x8CB92BA72F3D8DD7)
	next := func() uint64 { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed }
	his := func() uint64 {
		switch next() % 6 {
		case 0, 1:
			return 0
		case 2:
			return bid.MaxCoeff128Hi
		case 3:
			return bid.MaxCoeff128Hi + 1 + next()%4
		case 4:
			return next() % bid.MaxCoeff128Hi
		}
		return next()
	}
	los := func(hi uint64) uint64 {
		switch next() % 6 {
		case 0:
			return 0
		case 1:
			if hi == bid.MaxCoeff128Hi {
				return bid.MaxCoeff128Lo - 1 + next()%3
			}
		case 2:
			return next() % 100000000
		case 3:
			return ^uint64(0) - next()%3
		}
		return next()
	}
	exps := func() int {
		switch next() % 5 {
		case 0:
			return bid.MinExp128 - 3 + int(next()%7)
		case 1:
			return bid.MaxExp128 - 3 + int(next()%7)
		case 2:
			return int(int64(next()))
		case 3:
			return int(next()%40) - 20
		}
		return int(next()%20000) - 10000
	}
	for i := 0; i < 2000000; i++ {
		neg := next()&1 != 0
		hi := his()
		lo := los(hi)
		exp := exps()
		for m := bid.RoundingDirection(0); m <= 6; m++ {
			gh, gl := Bits128(Compose128(neg, hi, lo, exp, m))
			wh, wl := Bits128(ComposeGeneral128(neg, hi, lo, exp, m))
			if gh != wh || gl != wl {
				t.Fatalf("compose128(%v, %#x, %#x, %d, %v) = %#x %#x, want %#x %#x", neg, hi, lo, exp, m, gh, gl, wh, wl)
			}
		}
	}
}
