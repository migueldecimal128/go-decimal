// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package decimal_test

import (
	. "internal/decimal"
	"math"
	"testing"
)

// TestComposeOneWord checks Compose's one-word fast path (a coefficient
// below 2^63, an exponent in range) against its rounding path, bit for bit,
// on both sides of every boundary of the fast path.
func TestComposeOneWord(t *testing.T) {
	coeffs := []uint64{
		0, 1, 9, 10, 1234, 999999999999999999, 1<<63 - 1, 1 << 63, math.MaxUint64,
		5000000000000000000, 15, 25, 35,
	}
	exps := []int{
		math.MinInt, math.MinInt32, -100000, -6200, -6195, -6177, -6176, -6175, -2, 0, 2,
		6100, 6110, 6111, 6112, 6125, 6129, 6130, 6145, 6146, 6200, 100000, math.MaxInt32, math.MaxInt,
	}
	his := []uint64{0, 1, 1 << 40}
	for _, hi := range his {
		for _, lo := range coeffs {
			for _, exp := range exps {
				for _, neg := range []bool{false, true} {
					got := Compose[decimal128](neg, hi, lo, exp)
					want := Compose128Round(neg, hi, lo, exp)
					gh, gl := Bits128(got)
					wh, wl := Bits128(want)
					if gh != wh || gl != wl {
						t.Errorf("Compose(%v, %#x, %d, %d) = %#016x %#016x, want %#016x %#016x",
							neg, hi, lo, exp, gh, gl, wh, wl)
					}
				}
			}
		}
	}
}

// TestComposeDecomposeRoundTrip checks that Compose of Decompose's parts
// gives back x for one-word values, through the fast path.
func TestComposeDecomposeRoundTrip(t *testing.T) {
	for _, lo := range []uint64{0, 1, 7, 1234, 1<<63 - 1} {
		for _, exp := range []int{-6176, -2, 0, 6111} {
			for _, neg := range []bool{false, true} {
				x := Compose128Round(neg, 0, lo, exp)
				n, hi, l, e, ok := Decompose(x)
				if !ok {
					t.Fatalf("Decompose(%v, %d, %d) not finite", neg, lo, exp)
				}
				y := Compose[decimal128](n, hi, l, e)
				xh, xl := Bits128(x)
				yh, yl := Bits128(y)
				if xh != yh || xl != yl {
					t.Errorf("Compose(Decompose(%v, %d, %d)) = %#016x %#016x, want %#016x %#016x",
						neg, lo, exp, yh, yl, xh, xl)
				}
			}
		}
	}
}

// BenchmarkComposeCentsOneWord is Compose of a one-word coefficient at
// exponent -2, as a reader of a DECIMAL(p, 2) column calls it.
func BenchmarkComposeCentsOneWord(b *testing.B) {
	var sink decimal128
	for i := 0; i < b.N; i++ {
		sink = Compose[decimal128](i&1 != 0, 0, uint64(i)&0xFFFFF, -2)
	}
	composeSink = sink
}

var composeSink decimal128
