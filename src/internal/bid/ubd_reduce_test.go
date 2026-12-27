// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	. "internal/bid"
	"testing"
)

// TestUBDReduceWordPath compares UBDReduce128 with its general path,
// UBDReduceGeneral128: one-word coefficients with 0 to 19 trailing zeros at
// every exponent, the top of the exponent range above all, zeros, wide
// coefficients and specials.
func TestUBDReduceWordPath(t *testing.T) {
	seed := uint64(0x2545F4914F6CDD1D)
	next := func() uint64 { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed }
	pow10 := [20]uint64{1}
	for i := 1; i < 20; i++ {
		pow10[i] = pow10[i-1] * 10
	}
	check := func(x UBD128) {
		if g, w := UBDReduce128(x), UBDReduceGeneral128(x); g != w {
			t.Fatalf("x=%#v: got %#v want %#v", x, g, w)
		}
	}
	for _, x := range []UBD128{
		{Hi: UBDInfHi}, {Hi: UBDInfHi | UBDSignHi}, {Hi: UBDNaNHi}, {Hi: UBDNaNHi | UBDSignHi, Lo: 7},
		{Hi: UBDSNaNHi}, {Hi: UBDSNaNHi | UBDSignHi, Lo: 123},
	} {
		check(x)
	}
	for z := 0; z < 20; z++ { // c = 10^z and its largest word multiple, every exponent near the top
		for _, c := range []uint64{pow10[z], ^uint64(0) / pow10[z] * pow10[z]} {
			for e := MaxExp128 - 40; e <= MaxExp128; e++ {
				check(UBDPack128(false, Uint128{Lo: c}, e))
				check(UBDPack128(true, Uint128{Lo: c}, e))
			}
		}
	}
	for i := 0; i < 3000000; i++ {
		var e int
		switch next() % 3 {
		case 0:
			e = MaxExp128 - int(next()%45)
		case 1:
			e = MinExp128 + int(next()%45)
		default:
			e = int(next()%uint64(MaxExp128-MinExp128+1)) + MinExp128
		}
		var c Uint128
		switch next() % 6 {
		case 0:
		case 1:
			c = Uint128{Hi: next() % MaxCoeff128Hi, Lo: next()}
		case 2:
			c = Uint128{Lo: next()}
		default:
			z := next() % 20
			c = Uint128{Lo: next() % (^uint64(0) / pow10[z]) * pow10[z]}
		}
		check(UBDPack128(next()&1 != 0, c, e))
	}
}
