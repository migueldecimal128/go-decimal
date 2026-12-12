// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid

// The text styles of the General Decimal Arithmetic specification, for
// math/decimal's Text and Append: the to-scientific-string form
// (AppendSci128), always exponential notation, the to-engineering-string
// form, and the coefficient and exponent as they are stored. The styles
// and their names follow github.com/migueldecimal128/decimal128-go. Every
// style writes an infinity and a NaN as the to-scientific-string form
// does: "Infinity", "-Infinity", "NaN", "-sNaN42".
const (
	// StyleAutomatic is the to-scientific-string form: plain notation
	// when the exponent is at most 0 and the adjusted exponent at least
	// -6, exponential notation otherwise ("1.50", "1.2E-7", "1E+3").
	StyleAutomatic = iota
	// StyleExponential is always exponential notation, one digit before
	// the point ("1.50E+0", "1E+3").
	StyleExponential
	// StyleEngineering is the to-engineering-string form: plain notation
	// where StyleAutomatic has it, and otherwise an exponent that is a
	// multiple of three, with one to three digits before the point
	// ("12.3E+3", "0.00E+6" for 0E+4). Where it pads the coefficient
	// with zeros ("10E+3" for 1E+4) the printed form does not show the
	// quantum.
	StyleEngineering
	// StyleCoefficientExponent is the coefficient's digits and the
	// exponent, with no point ("150E-2", "0E+0").
	StyleCoefficientExponent
)

// UBDAppendText128 appends the UBD x in the given style (StyleAutomatic
// and the others) and returns the extended buffer. A short value
// (IsShort128) is plain notation in StyleAutomatic and StyleEngineering,
// and with ShortLen128 bytes of spare capacity is written by PutShort128
// straight into dst.
func UBDAppendText128(dst []byte, x UBD128, style int) []byte {
	if style == StyleAutomatic || style == StyleEngineering && UBDIsShort128(x) {
		return ubdAppendSci128(dst, x)
	}
	if !UBDIsFinite128(x) {
		return ubdAppendRest128(dst, x, true)
	}
	var buf [Precision128]byte
	_, neg, n, exp := UBDUnpackDigits128(&buf, x)
	return appendStyled(dst, neg, buf[Precision128-n:], exp, style)
}

// DPDAppendText128 is UBDAppendText128 for the DPD x. A finite value's
// digits come from the BCD of its declets, with no conversion to UBD: a
// short value's from DPDShortParts128, written by DPDPutShort128 as
// strconv writes it, any other's from DPDUnpackDigits128. Only an infinity
// or a NaN is converted, to be written by the UBD path.
func DPDAppendText128(dst []byte, x Uint128, style int) []byte {
	if i := len(dst); (style == StyleAutomatic || style == StyleEngineering) &&
		cap(dst)-i >= ShortLen128 && DPDUnderTenDigits128(x) {
		if sign, frac, c, ok := DPDShortParts128(x, false); ok {
			return dst[:i+DPDPutShort128((*[ShortLen128]byte)(dst[i:i+ShortLen128]), sign, frac, c)]
		}
	}
	var buf [Precision128]byte
	kind, neg, n, exp := DPDUnpackDigits128(&buf, x)
	if kind != KindFinite {
		u := UBDFromDPD128(x)
		return ubdAppendRest128(dst, UBD128{Lo: u.Lo, Hi: u.Hi}, true)
	}
	return appendStyled(dst, neg, buf[Precision128-n:], exp, style)
}

// zeroDigit is the coefficient of a zero, which the unpacking writes no
// digit for.
var zeroDigit = [1]byte{'0'}

// appendStyled appends the finite value (-1)^neg × digs × 10^exp in the
// given style. digs has no leading zeros, and is empty for a zero.
func appendStyled(dst []byte, neg bool, digs []byte, exp, style int) []byte {
	if len(digs) == 0 {
		digs = zeroDigit[:]
	}
	switch style {
	case StyleExponential:
		if neg {
			dst = append(dst, '-')
		}
		dst = append(dst, digs[0])
		if len(digs) > 1 {
			dst = append(dst, '.')
			dst = append(dst, digs[1:]...)
		}
		return appendExpPart(dst, exp+len(digs)-1)
	case StyleEngineering:
		return appendEngDecimal(dst, neg, digs, exp)
	case StyleCoefficientExponent:
		if neg {
			dst = append(dst, '-')
		}
		dst = append(dst, digs...)
		return appendExpPart(dst, exp)
	}
	return appendSciDecimal(dst, neg, digs, exp)
}

// appendExpPart appends "E", the sign of e and its digits.
func appendExpPart(dst []byte, e int) []byte {
	dst = append(dst, 'E', '+')
	if e < 0 {
		dst[len(dst)-1] = '-'
		e = -e
	}
	return appendExpDigits(dst, e)
}

// appendEngDecimal is appendSciDecimal for the to-engineering-string form.
// Where the to-scientific-string form is exponential, the exponent is
// lowered to a multiple of three, which puts one to three digits before
// the point, padded with zeros when the coefficient is shorter ("1E+4" is
// "10E+3"). A zero's exponent is raised to a multiple of three instead,
// with that many zeros after the point ("0E+4" is "0.00E+6"). An exponent
// of 0 is not written.
func appendEngDecimal(dst []byte, neg bool, digs []byte, exp int) []byte {
	n := len(digs)
	adj := exp + n - 1 // the adjusted exponent
	if exp <= 0 && adj >= -6 {
		return appendSciDecimal(dst, neg, digs, exp)
	}
	if neg {
		dst = append(dst, '-')
	}
	m := (adj%3 + 3) % 3 // adj less the multiple of three below it
	var e int
	if digs[0] == '0' {
		z := (3 - m) % 3
		dst = append(dst, '0')
		if z > 0 {
			dst = append(dst, '.')
			for range z {
				dst = append(dst, '0')
			}
		}
		e = adj + z
	} else {
		left := 1 + m // the digits before the point
		if n > left {
			dst = append(dst, digs[:left]...)
			dst = append(dst, '.')
			dst = append(dst, digs[left:]...)
		} else {
			dst = append(dst, digs...)
			for range left - n {
				dst = append(dst, '0')
			}
		}
		e = adj - m
	}
	if e == 0 {
		return dst
	}
	return appendExpPart(dst, e)
}
