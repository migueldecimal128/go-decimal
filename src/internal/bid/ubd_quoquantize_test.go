// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	. "internal/bid"
	"testing"
)

// TestUBDQuoQuantizeWordPathRandom compares UBDQuoQuantize128 with its
// general path, UBDQuoQuantizeGeneral128, on random operands: every
// exponent free, wide and one-word coefficients, specials, zeros, and the
// edges of the exponent range.
func TestUBDQuoQuantizeWordPathRandom(t *testing.T) {
	seed := uint64(0x9E3779B97F4A7C15)
	next := func() uint64 { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed }
	pow10 := func(n int) uint64 {
		p := uint64(1)
		for ; n > 0; n-- {
			p *= 10
		}
		return p
	}
	special := []UBD128{
		{Hi: UBDInfHi}, {Hi: UBDInfHi | UBDSignHi}, {Hi: UBDNaNHi}, {Hi: UBDNaNHi | UBDSignHi, Lo: 7}, {Hi: UBDSNaNHi}, {Hi: UBDSNaNHi, Lo: 123},
	}
	coeff := func() Uint128 {
		switch next() % 8 {
		case 0:
			return Uint128{}
		case 1:
			return Uint128{Lo: next() % pow10(int(next()%20))}
		case 2:
			return Uint128{Lo: ^uint64(0) - next()%4}
		case 3: // wide, at most MaxCoeff128
			return Uint128{Hi: next() % MaxCoeff128Hi, Lo: next()}
		case 4:
			return Uint128{Hi: MaxCoeff128Hi, Lo: MaxCoeff128Lo}
		case 5:
			return Uint128{Lo: pow10(int(next() % 20))}
		default:
			return Uint128{Lo: next() % 100000000}
		}
	}
	exp := func(base int) int {
		var e int
		switch next() % 4 {
		case 0:
			e = int(next()%uint64(MaxExp128-MinExp128+1)) + MinExp128
		case 1:
			e = MinExp128 + int(next()%45)
		case 2:
			e = MaxExp128 - int(next()%45)
		default:
			e = base + int(next()%61) - 30
		}
		return min(max(e, MinExp128), MaxExp128)
	}
	operand := func(base int) UBD128 {
		if next()%23 == 0 {
			return special[next()%uint64(len(special))]
		}
		return UBDPack128(next()&1 != 0, coeff(), exp(base))
	}
	modes := []RoundingDirection{0, 1, 2, 3, 4, 5, 6, 99}
	n := 3000000
	if testing.Short() {
		n = 300000
	}
	for i := 0; i < n; i++ {
		base := exp(0)
		x, y, q := operand(base), operand(base), operand(base)
		for _, m := range modes {
			if g, w := UBDQuoQuantize128(x, y, q, m), UBDQuoQuantizeGeneral128(x, y, q, m); g != w {
				t.Fatalf("x=%#v y=%#v q=%#v mode=%v: got %#v want %#v", x, y, q, m, g, w)
			}
		}
	}
}

// TestUBDQuoQuantizeWordPathNearScale keeps the scale within the word path's reach, so
// most triples take it: one-word coefficients, exponents a few digits apart.
func TestUBDQuoQuantizeWordPathNearScale(t *testing.T) {
	seed := uint64(0xD1B54A32D192ED03)
	next := func() uint64 { seed ^= seed << 13; seed ^= seed >> 7; seed ^= seed << 17; return seed }
	modes := []RoundingDirection{0, 1, 2, 3, 4, 5, 6, 99}
	word := func() uint64 {
		switch next() % 5 {
		case 0:
			return next()
		case 1:
			return next() % 1000
		case 2:
			return next() % 10000000000
		case 3:
			return ^uint64(0) - next()%8
		}
		return next() % 1000000
	}
	n := 3000000
	if testing.Short() {
		n = 300000
	}
	for i := 0; i < n; i++ {
		e := int(next()%uint64(MaxExp128-MinExp128+1)) + MinExp128
		if next()%4 == 0 {
			e = MinExp128 + int(next()%25)
		} else if next()%4 == 0 {
			e = MaxExp128 - int(next()%25)
		}
		ex := min(max(e+int(next()%45)-22, MinExp128), MaxExp128)
		ey := min(max(e+int(next()%21)-10, MinExp128), MaxExp128)
		eq := min(max(e+int(next()%9)-4, MinExp128), MaxExp128)
		x := UBDPack128(next()&1 != 0, Uint128{Lo: word()}, ex)
		y := UBDPack128(next()&1 != 0, Uint128{Lo: word() >> (next() % 64)}, ey)
		q := UBDPack128(next()&1 != 0, Uint128{Lo: next() % 1000}, eq)
		for _, m := range modes {
			if g, w := UBDQuoQuantize128(x, y, q, m), UBDQuoQuantizeGeneral128(x, y, q, m); g != w {
				t.Fatalf("x=%#v y=%#v q=%#v mode=%v: got %#v want %#v", x, y, q, m, g, w)
			}
		}
	}
}

// TestUBDQuoQuantizeWordPathCarry takes quotients whose low word is all ones, a·10^s / b =
// k·2^64 + 2^64-1 with a remainder, so that rounding up carries into the
// high word.
func TestUBDQuoQuantizeWordPathCarry(t *testing.T) {
	for _, c := range []struct {
		a    uint64
		s    int
		b, r uint64
	}{
		{12912720851596686131, 1, 7, 5}, {16602069666338596454, 1, 9, 5},
		{11621448766437017518, 2, 9, 1}, {8116567392432202711, 2, 11, 7},
		{239807672958224171, 3, 13, 5}, {9463179709812999979, 3, 19, 11},
		{3093518981161091806, 4, 43, 11}, {3276141747490816367, 4, 48, 32},
	} {
		for _, e := range []int{-2, 0, MinExp128, MaxExp128 - c.s} {
			for _, neg := range []bool{false, true} {
				x := UBDPack128(neg, Uint128{Lo: c.a}, e+c.s)
				y := UBDPack128(false, Uint128{Lo: c.b}, 0)
				q := UBDPack128(false, Uint128{Lo: 1}, e)
				for _, m := range []RoundingDirection{0, 1, 2, 3, 4, 5, 6, 99} {
					if g, w := UBDQuoQuantize128(x, y, q, m), UBDQuoQuantizeGeneral128(x, y, q, m); g != w {
						t.Fatalf("x=%#v y=%#v q=%#v mode=%v: got %#v want %#v", x, y, q, m, g, w)
					}
				}
			}
		}
	}
}
