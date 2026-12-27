// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	. "internal/bid"
	"testing"
)

// TestUBDRemainderExactPack compares UBDRem128 and UBDMod128 with
// UBDRemainderGeneral128, whose exact results are rounded rather than
// packed: one-word and wide coefficients up to MaxCoeff128, exponents far
// apart and at the edges of the range, zeros, infinities and NaNs.
func TestUBDRemainderExactPack(t *testing.T) {
	seed := uint64(0x6A09E667F3BCC909)
	next := func() uint64 { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed }
	special := []UBD128{
		{Hi: UBDInfHi}, {Hi: UBDInfHi | UBDSignHi}, {Hi: UBDNaNHi}, {Hi: UBDNaNHi | UBDSignHi, Lo: 7}, {Hi: UBDSNaNHi, Lo: 9},
	}
	coeff := func() Uint128 {
		switch next() % 7 {
		case 0:
			return Uint128{}
		case 1:
			return Uint128{Hi: MaxCoeff128Hi, Lo: MaxCoeff128Lo - next()%3}
		case 2:
			return Uint128{Hi: next() % MaxCoeff128Hi, Lo: next()}
		case 3:
			return Uint128{Lo: next() % 1000}
		case 4:
			return Uint128{Lo: next()}
		}
		return Uint128{Lo: next() % 100000000}
	}
	exp := func(base int) int {
		var e int
		switch next() % 4 {
		case 0:
			e = MinExp128 + int(next()%40)
		case 1:
			e = MaxExp128 - int(next()%40)
		case 2:
			e = int(next()%uint64(MaxExp128-MinExp128+1)) + MinExp128
		default:
			e = base + int(next()%81) - 40
		}
		return min(max(e, MinExp128), MaxExp128)
	}
	operand := func(base int) UBD128 {
		if next()%29 == 0 {
			return special[next()%uint64(len(special))]
		}
		return UBDPack128(next()&1 != 0, coeff(), exp(base))
	}
	for i := 0; i < 2000000; i++ {
		base := exp(0)
		x, y := operand(base), operand(base)
		if g, w := UBDRem128(x, y), UBDRemainderGeneral128(x, y, true); g != w {
			t.Fatalf("UBDRem128(%#v, %#v) = %#v, want %#v", x, y, g, w)
		}
		if g, w := UBDMod128(x, y), UBDRemainderGeneral128(x, y, false); g != w {
			t.Fatalf("UBDMod128(%#v, %#v) = %#v, want %#v", x, y, g, w)
		}
	}
}
