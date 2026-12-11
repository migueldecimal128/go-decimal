// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package decimal_test

import (
	"errors"
	"math/big"
	"math/decimal"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

var parseDirs = []decimal.RoundingDirection{
	decimal.RoundTiesToEven, decimal.RoundTiesToAway, decimal.RoundTowardZero, decimal.RoundAwayFromZero,
	decimal.RoundTowardNegative, decimal.RoundTowardPositive, decimal.Round05Up,
}

func parseBits(d decimal128) [2]uint64 { hi, lo := decimal.BID128bits(d); return [2]uint64{hi, lo} }

// parseRat is the exact value of a finite d.
func parseRat(d decimal128) *big.Rat {
	neg, hi, lo, exp, _ := decimal.Decompose(d)
	c := new(big.Int).Lsh(new(big.Int).SetUint64(hi), 64)
	c.Or(c, new(big.Int).SetUint64(lo))
	if neg {
		c.Neg(c)
	}
	r := new(big.Rat).SetInt(c)
	p := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(max(exp, -exp))), nil))
	if exp >= 0 {
		return r.Mul(r, p)
	}
	return r.Quo(r, p)
}

// parseLastDigit is the last digit of d's coefficient.
func parseLastDigit(d decimal128) uint64 {
	_, hi, lo, _, _ := decimal.Decompose(d)
	c := new(big.Int).Lsh(new(big.Int).SetUint64(hi), 64)
	c.Or(c, new(big.Int).SetUint64(lo))
	return new(big.Int).Mod(c, big.NewInt(10)).Uint64()
}

// parseNumeral returns a random numeral of 1 to 60 digits whose leading
// digit has an exponent in [minLead, maxLead], sometimes with underscores
// between digits, and the same numeral without them.
func parseNumeral(rng *rand.Rand, minLead, maxLead int) (s, plain string) {
	n := 1 + rng.IntN(60)
	if rng.IntN(4) == 0 {
		n = 1 + rng.IntN(20)
	}
	d := make([]byte, n)
	for i := range d {
		d[i] = byte('0' + rng.IntN(10))
	}
	if rng.IntN(8) != 0 {
		d[0] = byte('1' + rng.IntN(9))
	}
	if rng.IntN(4) == 0 { // trailing zeros: a quantum to keep
		for i := n - 1 - rng.IntN(n); i < n; i++ {
			d[i] = '0'
		}
	}
	lead := minLead + rng.IntN(maxLead-minLead+1)
	k := 1 + rng.IntN(n) // digits before the point
	var b, p strings.Builder
	if rng.IntN(2) == 0 {
		b.WriteByte('-')
		p.WriteByte('-')
	}
	for i, c := range d {
		if i == k {
			b.WriteByte('.')
			p.WriteByte('.')
		} else if i > 0 && rng.IntN(10) == 0 {
			b.WriteByte('_')
		}
		b.WriteByte(c)
		p.WriteByte(c)
	}
	e := "e" + strconv.Itoa(lead-(k-1))
	b.WriteString(e)
	p.WriteString(e)
	return b.String(), p.String()
}

// TestParseDecimalDir checks RoundingDirection.ParseDecimal: in
// RoundTiesToEven it is strconv.ParseDecimal, bits and error class, and in
// every direction it is the exact value rounded once as the direction says,
// for numerals of up to 60 digits from the subnormal range to just below
// the largest value, for both sizes.
func TestParseDecimalDir(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	trials := 100000
	if testing.Short() {
		trials = 10000
	}
	for range trials {
		for _, size := range []struct{ bits, minLead, maxLead int }{{64, -420, 383}, {128, -6200, 6143}} {
			s, plain := parseNumeral(rng, size.minLead, size.maxLead)
			parseCheck(t, s, plain, size.bits)
		}
	}
}

func parseCheck(t *testing.T, s, plain string, bitSize int) {
	t.Helper()
	r := map[decimal.RoundingDirection]decimal128{}
	for _, rd := range parseDirs {
		d, err := rd.ParseDecimal(s, bitSize)
		if err != nil {
			t.Errorf("%v.ParseDecimal(%q, %d): %v", rd, s, bitSize, err)
			return
		}
		if bitSize == 64 && decimal128(decimal64(d)) != d {
			t.Errorf("%v.ParseDecimal(%q, 64) = %v, not a decimal64", rd, s, d)
		}
		r[rd] = d
	}
	want, err := strconv.ParseDecimal(s, bitSize)
	if err != nil || parseBits(r[decimal.RoundTiesToEven]) != parseBits(want) {
		t.Errorf("RoundTiesToEven.ParseDecimal(%q, %d) = %v, strconv.ParseDecimal %v, %v", s, bitSize, r[decimal.RoundTiesToEven], want, err)
	}
	exact, ok := new(big.Rat).SetString(plain)
	if !ok {
		t.Fatalf("big.Rat cannot read %q", plain)
	}
	dn, up := r[decimal.RoundTowardNegative], r[decimal.RoundTowardPositive]
	if parseRat(dn).Cmp(exact) > 0 || parseRat(up).Cmp(exact) < 0 {
		t.Errorf("ParseDecimal(%q, %d): RTN %v, RTP %v do not bracket the value", s, bitSize, dn, up)
		return
	}
	if parseRat(dn).Cmp(exact) == 0 {
		// Exact: every direction gives strconv's bits, quantum included.
		for _, rd := range parseDirs {
			if parseBits(r[rd]) != parseBits(want) {
				t.Errorf("%v.ParseDecimal(%q, %d) = %v, want the exact %v", rd, s, bitSize, r[rd], want)
			}
		}
		return
	}
	var next decimal128
	if bitSize == 64 {
		next = decimal128(decimal.Nextafter(decimal64(dn), decimal64(up)))
	} else {
		next = decimal.Nextafter(dn, up)
	}
	if next != up {
		t.Errorf("ParseDecimal(%q, %d): RTN %v and RTP %v are not adjacent", s, bitSize, dn, up)
		return
	}
	zero, away := dn, up
	if exact.Sign() < 0 {
		zero, away = up, dn
	}
	dz := new(big.Rat).Sub(exact, parseRat(zero))
	da := new(big.Rat).Sub(parseRat(away), exact)
	dz.Abs(dz)
	da.Abs(da)
	nearest := func(tie decimal128) decimal128 {
		switch dz.Cmp(da) {
		case -1:
			return zero
		case 1:
			return away
		}
		return tie
	}
	even := zero
	if parseLastDigit(zero)%2 != 0 {
		even = away
	}
	r05 := zero
	if d := parseLastDigit(zero); d == 0 || d == 5 {
		r05 = away
	}
	exp := map[decimal.RoundingDirection]decimal128{
		decimal.RoundTiesToEven: nearest(even), decimal.RoundTiesToAway: nearest(away),
		decimal.RoundTowardZero: zero, decimal.RoundAwayFromZero: away,
		decimal.RoundTowardNegative: dn, decimal.RoundTowardPositive: up, decimal.Round05Up: r05,
	}
	for _, rd := range parseDirs {
		if r[rd] != exp[rd] || decimal.Signbit(r[rd]) != (exact.Sign() < 0) {
			t.Errorf("%v.ParseDecimal(%q, %d) = %v, want %v", rd, s, bitSize, r[rd], exp[rd])
		}
	}
}

// TestParseDecimalDirSpecial checks the words, the errors, overflow by
// direction and that hexadecimal numerals are refused.
func TestParseDecimalDirSpecial(t *testing.T) {
	for _, rd := range parseDirs {
		for _, bitSize := range []int{64, 128} {
			for _, s := range []string{"inf", "-Infinity", "NaN", "-nan", "1_000", "-0", "0e-9999", "1.50"} {
				got, err := rd.ParseDecimal(s, bitSize)
				want, werr := strconv.ParseDecimal(s, bitSize)
				if (err == nil) != (werr == nil) || got != want && !(decimal.IsNaN(got) && decimal.IsNaN(want)) || decimal.Signbit(got) != decimal.Signbit(want) {
					t.Errorf("%v.ParseDecimal(%q, %d) = %v, %v; strconv %v, %v", rd, s, bitSize, got, err, want, werr)
				}
			}
			for _, s := range []string{"", "x", "1_", "_1", "1__0", "1e", "sNaN", "nan5", "NaN0", "inf_", "0x1p3", "-0x10", " 1", "1 "} {
				got, err := rd.ParseDecimal(s, bitSize)
				var pe *decimal.ParseError
				if got != 0 || !errors.As(err, &pe) || pe.Num != s || !errors.Is(err, decimal.ErrSyntax) {
					t.Errorf("%v.ParseDecimal(%q, %d) = %v, %v; want 0 and a syntax error", rd, s, bitSize, got, err)
				}
			}
			// Below half the smallest subnormal: zero, or the smallest
			// subnormal in the directions that round up in magnitude.
			for _, s := range []string{"1e-400", "-1e-400", "1e-7000"} {
				if bitSize == 128 && s != "1e-7000" {
					continue
				}
				neg := s[0] == '-'
				got, err := rd.ParseDecimal(s, bitSize)
				up := rd == decimal.RoundAwayFromZero || rd == decimal.Round05Up ||
					rd == decimal.RoundTowardPositive && !neg || rd == decimal.RoundTowardNegative && neg
				want := decimal128(0)
				if up {
					want = 1e-6176
					if bitSize == 64 {
						want = 1e-398
					}
				}
				if err != nil || decimal.Abs(got) != want || decimal.Signbit(got) != neg {
					t.Errorf("%v.ParseDecimal(%q, %d) = %v, %v; want magnitude %v", rd, s, bitSize, got, err, want)
				}
			}
			for _, neg := range []bool{false, true} {
				s := "1e385"
				if bitSize == 128 {
					s = "1e6145"
				}
				if neg {
					s = "-" + s
				}
				got, err := rd.ParseDecimal(s, bitSize)
				inf := rd == decimal.RoundTiesToEven || rd == decimal.RoundTiesToAway || rd == decimal.RoundAwayFromZero ||
					rd == decimal.RoundTowardPositive && !neg || rd == decimal.RoundTowardNegative && neg
				max := decimal128(decimal.MaxDecimal128)
				if bitSize == 64 {
					max = decimal128(decimal64(decimal.MaxDecimal64))
				}
				if inf {
					max = decimal.Inf[decimal128](1)
				}
				if neg {
					max = -max
				}
				if got != max || !errors.Is(err, decimal.ErrRange) {
					t.Errorf("%v.ParseDecimal(%q, %d) = %v, %v; want %v and a range error", rd, s, bitSize, got, err, max)
				}
			}
		}
	}
	if _, err := strconv.ParseDecimal("0x1p3", 128); err != nil {
		t.Errorf("strconv.ParseDecimal(0x1p3): %v; the comparison above assumes it is accepted", err)
	}
	_, err := decimal.RoundTowardZero.ParseDecimal("1\x00\"", 64)
	if want := `decimal.RoundingDirection.ParseDecimal: parsing "1\x00\"": invalid syntax`; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %s", err, want)
	}
}
