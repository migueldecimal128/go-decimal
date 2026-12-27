// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	"internal/bid"
	"math/rand/v2"
	"testing"
)

var composeDirs = []bid.RoundingDirection{
	bid.RoundTiesToEven, bid.RoundTiesToAway, bid.RoundTowardZero, bid.RoundAwayFromZero,
	bid.RoundTowardNegative, bid.RoundTowardPositive, bid.Round05Up,
}

// composeShifts returns the scale factors that TestDPDCompose tries on an
// operand at the exponent exp of a format with the bias and the largest
// exponent maxExp: small ones, ones that take the exponent just past each
// end of the range and far past it, and the extremes of an int.
func composeShifts(exp, bias, maxExp int, r *rand.Rand) []int {
	const intBits = 32 << (^uint(0) >> 63) // the size of an int: 32 or 64
	ns := []int{0, 1, -1, 7, -7, 1 << (intBits - 2), -1 << (intBits - 2)}
	for _, t := range []int{-bias, maxExp} { // each end of the range
		for _, d := range []int{-40, -35, -17, -2, -1, 0, 1, 2, 17, 35, 40} {
			ns = append(ns, t+d-exp)
		}
	}
	for _, t := range []int{-2 * bias, 2 * maxExp, -3 * bias, 3 * maxExp} {
		ns = append(ns, t-exp, t-exp+1, t-exp-1)
	}
	return append(ns, r.IntN(6*bias)-3*bias)
}

// TestDPDCompose checks DPDDecompose128, DPDCompose128 and DPDScaleBDir128,
// and their decimal64 forms, against the kernel, bit for bit: on operands
// of every kind from the oracle's generator, coefficients of every length
// up to 39 digits, and scale factors that keep the exponent in range,
// leave it at either end, and overflow or underflow in every direction.
func TestDPDCompose(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	g := newGen(dec128, "dpdcompose")
	for i := range numCases() {
		x := g.next(i)
		d := bid.DPDFromBID128(bid.Uint128{Hi: x.Hi, Lo: x.Lo})
		kind, neg, c, exp := bid.Unpack128(bid.Uint128{Hi: x.Hi, Lo: x.Lo})
		gn, gh, gl, ge, ok := bid.DPDDecompose128(d)
		if kind != bid.KindFinite {
			if ok || gn || gh|gl != 0 || ge != 0 {
				t.Fatalf("DPDDecompose128(%#x) = %v, %#x, %#x, %d, %v; want zeros, false", d, gn, gh, gl, ge, ok)
			}
			if _, ok := bid.DPDScaleBDir128(d, 3, bid.RoundTiesToEven); ok {
				t.Fatalf("DPDScaleBDir128(%#x) ok for an infinity or a NaN", d)
			}
			continue
		}
		if !ok || gn != neg || gh != c.Hi || gl != c.Lo || ge != exp {
			t.Fatalf("DPDDecompose128(%#x) = %v, %#x, %#x, %d, %v; want %v, %#x, %#x, %d, true", d, gn, gh, gl, ge, ok, neg, c.Hi, c.Lo, exp)
		}
		if got, ok := bid.DPDCompose128(neg, c.Hi, c.Lo, exp); !ok || got != d {
			t.Fatalf("DPDCompose128(Decompose(%#x)) = %#x, %v; want it back", d, got, ok)
		}
		for _, n := range composeShifts(exp, bid.Bias128, bid.MaxExp128, r) {
			for _, mode := range composeDirs {
				got, ok := bid.DPDScaleBDir128(d, n, mode)
				w, _ := bid.UBDRound128(neg, c, clampExp(exp, n), false, mode)
				if want := bid.DPDFromUBD128(bid.Uint128{Hi: w.Hi, Lo: w.Lo}); !ok || got != want {
					t.Fatalf("DPDScaleBDir128(%#x, %d, %v) = %#x, %v; want %#x", d, n, mode, got, ok, want)
				}
			}
		}
	}
	for range numCases() {
		neg := r.IntN(2) == 0
		hi, lo := r.Uint64(), r.Uint64()
		if s := r.IntN(128); s >= 64 {
			hi, lo = 0, lo>>(s-64)
		} else {
			hi >>= s
		}
		exp := r.IntN(2*bid.Bias128) - bid.Bias128 - 40
		got, ok := bid.DPDCompose128(neg, hi, lo, exp)
		c := bid.Uint128{Hi: hi, Lo: lo}
		fits := less128(c, pow10u128(bid.Precision128)) && -bid.Bias128 <= exp && exp <= bid.MaxExp128
		if ok != fits {
			t.Fatalf("DPDCompose128(%v, %#x, %#x, %d) ok = %v, want %v", neg, hi, lo, exp, ok, fits)
		}
		if w, st := bid.UBDRound128(neg, c, exp, false, bid.RoundTiesToEven); ok {
			if want := bid.DPDFromUBD128(bid.Uint128{Hi: w.Hi, Lo: w.Lo}); got != want || st != bid.Exact {
				t.Fatalf("DPDCompose128(%v, %#x, %#x, %d) = %#x; want %#x (status %v)", neg, hi, lo, exp, got, want, st)
			}
		}
	}

	g = newGen(dec64, "dpdcompose")
	for i := range numCases() {
		x := g.next(i).Lo
		d := bid.DPDFromBID64(x)
		kind, neg, c, exp := bid.Unpack64(x)
		gn, gc, ge, ok := bid.DPDDecompose64(d)
		if kind != bid.KindFinite {
			if ok || gn || gc != 0 || ge != 0 {
				t.Fatalf("DPDDecompose64(%#x) = %v, %d, %d, %v; want zeros, false", d, gn, gc, ge, ok)
			}
			if _, ok := bid.DPDScaleBDir64(d, 3, bid.RoundTiesToEven); ok {
				t.Fatalf("DPDScaleBDir64(%#x) ok for an infinity or a NaN", d)
			}
			continue
		}
		if !ok || gn != neg || gc != c || ge != exp {
			t.Fatalf("DPDDecompose64(%#x) = %v, %d, %d, %v; want %v, %d, %d, true", d, gn, gc, ge, ok, neg, c, exp)
		}
		if got, ok := bid.DPDCompose64(neg, c, exp); !ok || got != d {
			t.Fatalf("DPDCompose64(Decompose(%#x)) = %#x, %v; want it back", d, got, ok)
		}
		for _, n := range composeShifts(exp, bid.Bias64, bid.MaxExp64, r) {
			for _, mode := range composeDirs {
				got, ok := bid.DPDScaleBDir64(d, n, mode)
				w, _ := bid.Round64(neg, c, clampExp(exp, n), false, mode)
				if want := bid.DPDFromBID64(w); !ok || got != want {
					t.Fatalf("DPDScaleBDir64(%#x, %d, %v) = %#x, %v; want %#x", d, n, mode, got, ok, want)
				}
			}
		}
	}
	for range numCases() {
		neg := r.IntN(2) == 0
		c := r.Uint64() >> r.IntN(64)
		exp := r.IntN(2*bid.Bias64) - bid.Bias64 - 20
		got, ok := bid.DPDCompose64(neg, c, exp)
		fits := c <= bid.MaxCoeff64 && -bid.Bias64 <= exp && exp <= bid.MaxExp64
		if ok != fits {
			t.Fatalf("DPDCompose64(%v, %d, %d) ok = %v, want %v", neg, c, exp, ok, fits)
		}
		if w, st := bid.Round64(neg, c, exp, false, bid.RoundTiesToEven); ok {
			if want := bid.DPDFromBID64(w); got != want || st != bid.Exact {
				t.Fatalf("DPDCompose64(%v, %d, %d) = %#x; want %#x (status %v)", neg, c, exp, got, want, st)
			}
		}
	}
}

// clampExp returns exp + n, the exponent of a scaled operand, clamped to
// a range where every format's result is decided (an overflow or a value
// below half the least subnormal), so that it does not overflow an int.
func clampExp(exp, n int) int {
	const lim = 1 << 20
	return exp + min(max(n, -lim), lim)
}
