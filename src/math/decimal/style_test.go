// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build goexperiment.decimal

package decimal_test

import (
	"math/decimal"
	"strconv"
	"testing"
)

// TestText checks the four styles on both types, their names, and that a
// finite value's text in every style parses back to the value, and to its
// quantum in every style but StyleEngineering, whose padding zeros do not
// show it.
func TestText(t *testing.T) {
	styles := []decimal.Style{decimal.StyleAutomatic, decimal.StyleExponential,
		decimal.StyleEngineering, decimal.StyleCoefficientExponent}
	for _, tt := range []struct {
		x    decimal128
		want [4]string
	}{
		{1.50, [4]string{"1.50", "1.50E+0", "1.50", "150E-2"}},
		{-0.00000012, [4]string{"-1.2E-7", "-1.2E-7", "-120E-9", "-12E-8"}},
		{12e4, [4]string{"1.2E+5", "1.2E+5", "120E+3", "12E+4"}}, // the constant keeps its quantum
		{decimal.Inf[decimal128](-1), [4]string{"-Infinity", "-Infinity", "-Infinity", "-Infinity"}},
	} {
		for i, s := range styles {
			if got := decimal.Text(tt.x, s); got != tt.want[i] {
				t.Errorf("Text(%v, %v) = %q, want %q", tt.x, s, got, tt.want[i])
			}
			if got := string(decimal.Append([]byte("x="), tt.x, s)); got != "x="+tt.want[i] {
				t.Errorf("Append(x=, %v, %v) = %q", tt.x, s, got)
			}
		}
	}
	if got := decimal.Text(decimal64(2.50), decimal.StyleCoefficientExponent); got != "250E-2" {
		t.Errorf("decimal64 Text(2.50, CoefficientExponent) = %q", got)
	}
	for i, want := range []string{"Automatic", "Exponential", "Engineering", "CoefficientExponent"} {
		if got := styles[i].String(); got != want {
			t.Errorf("Style(%d).String() = %q, want %q", i, got, want)
		}
	}

	// Round trips at every length and across the exponents.
	c := decimal128(0)
	for k := 0; k <= 34; k++ {
		if k > 0 {
			c = c*10 + decimal128(k%9+1)
		}
		for e := -6176; e <= 6111; e += 97 {
			for _, x := range []decimal128{decimal.Ldexp(c, e), -decimal.Ldexp(c, e)} {
				for _, s := range styles {
					text := decimal.Text(x, s)
					y, err := strconv.ParseDecimal(text, 128)
					if err != nil || y != x || s != decimal.StyleEngineering && !decimal.SameQuantum(x, y) || decimal.Signbit(x) != decimal.Signbit(y) {
						t.Fatalf("Text(%v, %v) = %q, which parses to %v, %v", x, s, text, y, err)
					}
				}
			}
		}
	}
}
