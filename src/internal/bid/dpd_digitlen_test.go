// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	"internal/bid"
	mbits "math/bits"
	"math/rand/v2"
	"testing"
)

// dpdWithDigitLen returns a finite DPD decimal128 whose coefficient has n
// digits, a zero for n = 0, at a random exponent and sign.
func dpdWithDigitLen(r *rand.Rand, n int) bid.Uint128 {
	var hi, lo uint64
	for i := range n {
		d := uint64(r.IntN(10))
		if i == 0 {
			d = 1 + uint64(r.IntN(9))
		}
		h, l := mbits.Mul64(lo, 10)
		var c uint64
		lo, c = mbits.Add64(l, d, 0)
		hi = hi*10 + h + c
	}
	be := uint64(r.IntN(3 << 12)) // every biased exponent of decimal128, 0 to 12287
	x := bid.Uint128{Hi: be<<49 | hi, Lo: lo}
	if r.IntN(2) == 0 {
		x.Hi |= 1 << 63
	}
	return bid.DPDFromBID128(x)
}

// TestDPDCoeffDigitLen128 checks the digit count against the length the
// value was made with, for every length and exponent range: on ppc64le the
// count is POWER's reround, elsewhere the count of the declets.
func TestDPDCoeffDigitLen128(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := 0; n <= 34; n++ {
		for range 2000 {
			x := dpdWithDigitLen(r, n)
			if got := bid.DPDCoeffDigitLen128(x); got != n {
				t.Fatalf("DPDCoeffDigitLen128(%#x %#x) = %d, want %d", x.Hi, x.Lo, got, n)
			}
			if n == 0 {
				continue
			}
			if got := bid.DPDCoeffDigitLenNonzero128(x); got != n {
				t.Fatalf("DPDCoeffDigitLenNonzero128(%#x %#x) = %d, want %d", x.Hi, x.Lo, got, n)
			}
		}
	}
}
