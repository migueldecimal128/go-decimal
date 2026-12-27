// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	. "internal/bid"
	"testing"
)

// TestUBDDivPow10WordStrip compares the kernel's division by a power of ten with
// ubdDivLong128: divisors 10^0 to 10^19 at any exponent, dividends of one
// word with 0 to 19 trailing zeros and of two words, exponents at the edges
// of the range.
func TestUBDDivPow10WordStrip(t *testing.T) {
	seed := uint64(0xBB67AE8584CAA73B)
	next := func() uint64 { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed }
	var pow10 [20]uint64
	pow10[0] = 1
	for i := 1; i < 20; i++ {
		pow10[i] = pow10[i-1] * 10
	}
	exp := func() int {
		switch next() % 4 {
		case 0:
			return MinExp128 + int(next()%45)
		case 1:
			return MaxExp128 - int(next()%45)
		case 2:
			return int(next()%41) - 20
		}
		return int(next()%uint64(MaxExp128-MinExp128+1)) + MinExp128
	}
	for i := 0; i < 3000000; i++ {
		var c Uint128
		switch next() % 5 {
		case 0:
			c = Uint128{Hi: next() % MaxCoeff128Hi, Lo: next()}
		case 1:
			c = Uint128{Lo: next()}
		default:
			z := next() % 20
			c = Uint128{Lo: next() % (^uint64(0) / pow10[z]) * pow10[z]}
		}
		x := UBDPack128(next()&1 != 0, c, exp())
		y := UBDPack128(next()&1 != 0, Uint128{Lo: pow10[next()%20]}, exp())
		if g, w := UBDKernelDiv(x, y), UBDDivLong128(x, y, RoundTiesToEven); g != w {
			t.Fatalf("UBDKernelDiv(%#v, %#v) = %#v, want %#v", x, y, g, w)
		}
	}
}
