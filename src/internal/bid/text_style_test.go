// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid_test

import (
	"internal/bid"
	"math/rand/v2"
	"testing"
)

// TestTextStyles checks the four text styles on UBD and on DPD, against
// the forms of the General Decimal Arithmetic specification, and the
// automatic style against AppendSci128.
func TestTextStyles(t *testing.T) {
	for _, tt := range []struct {
		in                    string
		auto, exp, eng, coeff string
	}{
		{"1.50", "1.50", "1.50E+0", "1.50", "150E-2"},
		{"123", "123", "1.23E+2", "123", "123E+0"},
		{"-42", "-42", "-4.2E+1", "-42", "-42E+0"},
		{"1E+3", "1E+3", "1E+3", "1E+3", "1E+3"},
		{"1E+4", "1E+4", "1E+4", "10E+3", "1E+4"},
		{"12E+4", "1.2E+5", "1.2E+5", "120E+3", "12E+4"},
		{"12345E+1", "1.2345E+5", "1.2345E+5", "123.45E+3", "12345E+1"},
		{"1234567E+3", "1.234567E+9", "1.234567E+9", "1.234567E+9", "1234567E+3"},
		{"0.0000012", "0.0000012", "1.2E-6", "0.0000012", "12E-7"},
		{"-1.2E-7", "-1.2E-7", "-1.2E-7", "-120E-9", "-12E-8"},
		{"0", "0", "0E+0", "0", "0E+0"},
		{"-0", "-0", "-0E+0", "-0", "-0E+0"},
		{"0.000", "0.000", "0E-3", "0.000", "0E-3"},
		{"0E+3", "0E+3", "0E+3", "0E+3", "0E+3"},
		{"0E+4", "0E+4", "0E+4", "0.00E+6", "0E+4"},
		{"0E+5", "0E+5", "0E+5", "0.0E+6", "0E+5"},
		{"0E-7", "0E-7", "0E-7", "0.0E-6", "0E-7"},
		{"0E-8", "0E-8", "0E-8", "0.00E-6", "0E-8"},
		{"0E-9", "0E-9", "0E-9", "0E-9", "0E-9"},
		{"Infinity", "Infinity", "Infinity", "Infinity", "Infinity"},
		{"-Infinity", "-Infinity", "-Infinity", "-Infinity", "-Infinity"},
		{"NaN", "NaN", "NaN", "NaN", "NaN"},
		{"-sNaN42", "-sNaN42", "-sNaN42", "-sNaN42", "-sNaN42"},
	} {
		x, st := bid.Parse128(tt.in, bid.RoundTiesToEven)
		if st != 0 {
			t.Fatalf("Parse128(%q) status %v", tt.in, st)
		}
		for style, want := range []string{tt.auto, tt.exp, tt.eng, tt.coeff} {
			ubd, dpd := styled(x, style)
			if ubd != want || dpd != want {
				t.Errorf("%q style %d: UBD %q, DPD %q, want %q", tt.in, style, ubd, dpd, want)
			}
		}
	}

	// The short values, which have a path of their own, at every exponent
	// they span.
	for _, s := range []string{"0", "-0", "0.00", "0.0000", "7", "-42", "999999", "1.5", "12.34",
		"-3.25", "999999.99", "0.0001", "-0.0005", "12345678E-4", "99999999E-2", "1000", "-0.0"} {
		x, _ := bid.Parse128(s, bid.RoundTiesToEven)
		for style := range 4 {
			ubd, dpd := styled(x, style)
			want := s // plain notation in StyleAutomatic and StyleEngineering
			switch {
			case style == bid.StyleExponential || style == bid.StyleCoefficientExponent:
				want = ubd // checked by the cases above; here only the paths
			case s == "12345678E-4":
				want = "1234.5678"
			case s == "99999999E-2":
				want = "999999.99"
			}
			if ubd != want || dpd != want {
				t.Errorf("%q style %d: UBD %q, DPD %q, want %q", s, style, ubd, dpd, want)
			}
		}
	}

	// Every length and exponent: DPD agrees with UBD, and the automatic
	// style is AppendSci128.
	r := rand.New(rand.NewPCG(5, 6))
	for n := 0; n <= 34; n++ {
		for range 500 {
			x := bid.BIDFromDPD128(dpdWithDigitLen(r, n))
			sci := string(bid.AppendSci128(nil, x))
			for style := range 4 {
				ubd, dpd := styled(x, style)
				if ubd != dpd || style == bid.StyleAutomatic && ubd != sci {
					t.Fatalf("%s style %d: UBD %q, DPD %q", sci, style, ubd, dpd)
				}
			}
		}
	}
}

// styled is the BID x in the style, written from UBD and from DPD. Each is
// written twice, into no spare capacity and into ample, where the short
// values take their own path; the two must agree.
func styled(x bid.Uint128, style int) (ubd, dpd string) {
	u := bid.UBDFromBID128(x)
	w, d := bid.UBD128{Lo: u.Lo, Hi: u.Hi}, bid.DPDFromBID128(x)
	ubd = string(bid.UBDAppendText128(nil, w, style))
	dpd = string(bid.DPDAppendText128(nil, d, style))
	roomy := make([]byte, 0, 2*bid.MaxLen128)
	if r := string(bid.UBDAppendText128(roomy, w, style)); r != ubd {
		ubd += " (with room " + r + ")"
	}
	if r := string(bid.DPDAppendText128(roomy, d, style)); r != dpd {
		dpd += " (with room " + r + ")"
	}
	return ubd, dpd
}
