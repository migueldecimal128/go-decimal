// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid

import "math/bits"

// Compose, Decompose and scaleB in a rounding direction on the DPD
// encodings, for the DPD targets (NativeDPD, s390x and ppc64le). They are
// built from the functions below them, which the compiler lowers to
// single DFP instructions there, or to a few (cmd/compile/internal/ssagen's
// intrinsics.go); their Go bodies define what the instructions must give,
// and run only in the tests elsewhere. Each exported function returns,
// bit for bit, what the kernel gives on the same operands, or false where
// the operands need the kernel.

// DPDDecompose128 returns the sign, coefficient and exponent of the finite
// x, as Decompose does, with ok true; for an infinity or a NaN it returns
// zeros and ok false. A coefficient that fits the conversion to a 64-bit
// integer is converted at once, and a longer one in two parts joined in
// binary: on s390x, whose conversion is unsigned, a coefficient of at most
// 19 digits, else its 15 high digits and its 19 low digits; on ppc64le,
// whose conversion is signed and gives MaxInt64 for a coefficient of
// 2^63 or more, a coefficient below that, else its 16 high digits and its
// 18 low digits.
func DPDDecompose128(x Uint128) (neg bool, hi, lo uint64, exp int, ok bool) {
	be := dpdBiasedExp128(x)
	if be < 0 {
		return false, 0, 0, 0, false
	}
	neg = x.Hi&SignMask128Hi != 0
	var h, l, scale uint64
	if dpdUnsignedConvert {
		if dpdCoeffDigitLen128(x) <= 19 {
			return neg, 0, dpdCoeffWord128(x), be - Bias128, true
		}
		h = dpdCoeffWord128(dpdCoeffHigh15Digits128(x))
		l = dpdCoeffWord128(dpdCoeffLow19Digits128(x))
		scale = 1e19
	} else {
		if w := dpdCoeffInt64Sat128(x); w != maxInt64 {
			return neg, 0, uint64(w), be - Bias128, true
		}
		h = uint64(dpdCoeffInt64Sat128(dpdCoeffHigh16Digits128(x)))
		l = uint64(dpdCoeffInt64Sat128(dpdCoeffLow18Digits128(x)))
		scale = 1e18
	}
	hi, lo = bits.Mul64(h, scale)
	lo, c := bits.Add64(lo, l, 0)
	return neg, hi + c, lo, be - Bias128, true
}

// DPDCompose128 returns (-1)^neg × (hi × 2^64 + lo) × 10^exp and true
// when the coefficient has at most 34 digits and exp is one of
// decimal128's exponents: the value is then exact, with exponent exp, the
// same in every rounding direction. Otherwise it returns false, and the
// result needs the kernel's rounding.
func DPDCompose128(neg bool, hi, lo uint64, exp int) (Uint128, bool) {
	if exp < -Bias128 || exp > MaxExp128 {
		return Uint128{}, false
	}
	e := exp + Bias128
	var r Uint128
	switch {
	case hi == 0:
		r = dpdFromUint64Exp128(lo, e)
	case hi < maxCoeff128Hi || hi == maxCoeff128Hi && lo <= maxCoeff128Lo:
		r = dpdWithBiasedExp128(dpdFromCoeff128(hi, lo), e)
	default:
		return Uint128{}, false
	}
	if neg {
		r.Hi |= SignMask128Hi
	}
	return r, true
}

// maxCoeff128Hi and maxCoeff128Lo are the words of 10^34 - 1, the largest
// decimal128 coefficient.
const (
	maxCoeff128Hi = 0x0001ED09BEAD87C0
	maxCoeff128Lo = 0x378D8E63FFFFFFFF
)

// DPDScaleBDir128 returns the finite x × 10^n rounded in mode, as the
// kernel's scaleB in a direction gives it, and true; for an infinity or a
// NaN it returns false. An exponent Q(x) + n in range is the exact Insert
// Biased Exponent of DPDScaleB128. Otherwise the product is one multiply
// in mode, of x and 1, each at an exponent in range, whose exponents sum
// to Q(x) + n: the multiply rounds the exact value once, overflowing to an
// infinity or the largest finite value, or underflowing to a subnormal or
// zero, as mode directs, with the exponent the kernel gives. A sum beyond
// the reach of two exponents in range is clamped to it: the value then
// overflows, or is below half the least subnormal, either way.
func DPDScaleBDir128(x Uint128, n int, mode RoundingDirection) (Uint128, bool) {
	if r, ok := DPDScaleB128(x, n); ok {
		return r, true
	}
	e := dpdBiasedExp128(x)
	if e < 0 {
		return x, false
	}
	const m = maxBiasedExp128
	n = min(max(n, -3*m), 3*m)
	s := min(max(e+n+Bias128, 0), 2*m) // the biased exponents' sum
	b := min(max(n+Bias128, 0), m)
	one := Uint128{Hi: dpdExpZero128, Lo: 1}
	return dpdMulDir128(dpdWithBiasedExp128(x, s-b), dpdWithBiasedExp128(one, b), mode), true
}

// DPDDecompose64 is DPDDecompose128 for decimal64, whose coefficient fits
// a uint64.
func DPDDecompose64(x uint64) (neg bool, c uint64, exp int, ok bool) {
	be := dpdBiasedExp64(x)
	if be < 0 {
		return false, 0, 0, false
	}
	return x&SignMask64 != 0, dpdCoeff64(x), be - Bias64, true
}

// DPDCompose64 is DPDCompose128 for decimal64: (-1)^neg × c × 10^exp, and
// true, when c has at most 16 digits and exp is in range.
func DPDCompose64(neg bool, c uint64, exp int) (uint64, bool) {
	if c > MaxCoeff64 || exp < -Bias64 || exp > MaxExp64 {
		return 0, false
	}
	e := exp + Bias64
	r := dpdFromUint64Exp64(c, e)
	if neg {
		r |= SignMask64
	}
	return r, true
}

// maxBiasedExp64 is the largest biased exponent of a decimal64.
const maxBiasedExp64 = MaxExp64 + Bias64

// DPDScaleBDir64 is DPDScaleBDir128 for decimal64, the exact path
// included.
func DPDScaleBDir64(x uint64, n int, mode RoundingDirection) (uint64, bool) {
	e := dpdBiasedExp64(x)
	if e < 0 {
		return x, false
	}
	const m = maxBiasedExp64
	n = min(max(n, -3*m), 3*m)
	if t := e + n; 0 <= t && t <= m {
		return dpdWithBiasedExp64(x, t), true
	}
	s := min(max(e+n+Bias64, 0), 2*m)
	b := min(max(n+Bias64, 0), m)
	return dpdMulDir64(dpdWithBiasedExp64(x, s-b), dpdWithBiasedExp64(DPDZero64|1, b), mode), true
}

// The single instructions.

// dpdCoeffWord128 returns the coefficient of the finite x, of at most 19
// digits, as CONVERT TO LOGICAL (CLGXTR) gives it toward zero for x with
// its sign cleared and its exponent 0 (INSERT BIASED EXPONENT, IEXTR).
func dpdCoeffWord128(x Uint128) uint64 { return dpdUBD(x).Lo }

// dpdCoeffHigh15Digits128 returns the finite x with its coefficient
// shifted right 19 digits, as SHIFT SIGNIFICAND RIGHT (SRXT) gives it:
// the coefficient's high 15 digits, with x's sign and exponent.
func dpdCoeffHigh15Digits128(x Uint128) Uint128 {
	u := dpdUBD(x)
	q, _ := bits.Div64(u.Hi&UBDCoeffMaskHi, u.Lo, 1e19)
	return DPDFromUBD128(Uint128{Hi: u.Hi &^ UBDCoeffMaskHi, Lo: q})
}

// dpdCoeffLow19Digits128 returns the finite x with the coefficient's 19
// low digits alone, as SHIFT SIGNIFICAND LEFT 15 digits (SLXT) and then
// RIGHT 15 (SRXT) give it, with x's sign and exponent.
func dpdCoeffLow19Digits128(x Uint128) Uint128 {
	u := dpdUBD(x)
	_, r := bits.Div64(u.Hi&UBDCoeffMaskHi, u.Lo, 1e19)
	return DPDFromUBD128(Uint128{Hi: u.Hi &^ UBDCoeffMaskHi, Lo: r})
}

// dpdCoeffInt64Sat128 returns the coefficient of the finite x as DFP
// Convert To Fixed Quad (DCTFIXQ) gives it for x with its sign cleared and
// its exponent 0 (DIEXQ): the coefficient if it is below 2^63, and
// MaxInt64 otherwise, the invalid-operation exception being disabled.
func dpdCoeffInt64Sat128(x Uint128) int64 {
	u := dpdUBD(x)
	if u.Hi&UBDCoeffMaskHi != 0 || u.Lo > maxInt64 {
		return maxInt64
	}
	return int64(u.Lo)
}

// dpdCoeffHigh16Digits128 returns the finite x with its coefficient
// shifted right 18 digits, as DFP Shift Significand Right Immediate Quad
// (DSCRIQ) gives it: the coefficient's high 16 digits, with x's sign and
// exponent.
func dpdCoeffHigh16Digits128(x Uint128) Uint128 {
	u := dpdUBD(x)
	q, _ := bits.Div64(u.Hi&UBDCoeffMaskHi, u.Lo, 1e18)
	return DPDFromUBD128(Uint128{Hi: u.Hi &^ UBDCoeffMaskHi, Lo: q})
}

// dpdCoeffLow18Digits128 returns the finite x with the coefficient's 18
// low digits alone, as DSCLIQ 16 digits and then DSCRIQ 16 give it, with
// x's sign and exponent.
func dpdCoeffLow18Digits128(x Uint128) Uint128 {
	u := dpdUBD(x)
	_, r := bits.Div64(u.Hi&UBDCoeffMaskHi, u.Lo, 1e18)
	return DPDFromUBD128(Uint128{Hi: u.Hi &^ UBDCoeffMaskHi, Lo: r})
}

// dpdFromUint64Exp128 returns the decimal128 c × 10^(e-Bias128),
// 0 <= e <= maxBiasedExp128: CONVERT FROM LOGICAL (CXLGTR), exact, and
// INSERT BIASED EXPONENT (IEXTR); on ppc64le DCFFIXQ of c as an int64 and
// an exact add of 2^64 when that is negative, then DIEXQ.
func dpdFromUint64Exp128(c uint64, e int) Uint128 {
	return dpdWithBiasedExp128(DPDFromUBD128(Uint128{Lo: c}), e)
}

// dpdFromCoeff128 returns the decimal128 of the coefficient hi × 2^64 +
// lo, at most 10^34 - 1, with exponent 0: CONVERT FROM LOGICAL (CXLGTR)
// of each word, the high one multiplied by 2^64 (MXTR) and the low one
// added (AXTR), each exact; on ppc64le the same with DCFFIXQ, DMULQ and
// DADDQ.
func dpdFromCoeff128(hi, lo uint64) Uint128 {
	return DPDFromUBD128(Uint128{Hi: hi, Lo: lo})
}

// dpdMulDir128 returns the finite x × y rounded in mode, as MULTIPLY
// (MXTRA) gives it with the direction in its rounding field, and DMULQ
// with the direction in FPSCR[DRN].
func dpdMulDir128(x, y Uint128, mode RoundingDirection) Uint128 {
	r := UBDMulDir128(dpdUBD(x), dpdUBD(y), mode)
	return DPDFromUBD128(Uint128{Hi: r.Hi, Lo: r.Lo})
}

// dpdBiasedExp64 is dpdBiasedExp128 for decimal64: EXTRACT BIASED
// EXPONENT (EEDTR).
func dpdBiasedExp64(x uint64) int {
	b := BIDFromDPD64(x)
	switch kind, _, _, exp := Unpack64(b); kind {
	case KindInf:
		return -1
	case KindNaN:
		if b&SignalingBit64 != 0 {
			return -3
		}
		return -2
	default:
		return exp + Bias64
	}
}

// dpdWithBiasedExp64 is dpdWithBiasedExp128 for decimal64: INSERT BIASED
// EXPONENT (IEDTR).
func dpdWithBiasedExp64(x uint64, e int) uint64 {
	lead, _ := dpdSplitComb(x >> dpdCombShift & 0x1F)
	return x&(SignMask64|dpdTrailingMask64) | dpdComb(lead, uint64(e)>>8)<<dpdCombShift |
		uint64(e)&dpdExpContMask64<<dpdExpContShift64
}

// dpdCoeff64 returns the coefficient of the finite x, as CONVERT TO
// LOGICAL (CLGDTR) gives it toward zero for x with its sign cleared and
// its exponent 0 (IEDTR).
func dpdCoeff64(x uint64) uint64 {
	_, _, c, _ := Unpack64(BIDFromDPD64(x))
	return c
}

// dpdFromUint64Exp64 returns the decimal64 c × 10^(e-Bias64), c at most
// MaxCoeff64 and 0 <= e <= maxBiasedExp64: CONVERT FROM LOGICAL (CDLGTR),
// exact, and INSERT BIASED EXPONENT (IEDTR).
func dpdFromUint64Exp64(c uint64, e int) uint64 {
	r, _ := Round64(false, c, e-Bias64, false, RoundTiesToEven)
	return DPDFromBID64(r)
}

// dpdMulDir64 is dpdMulDir128 for decimal64: MULTIPLY (MDTRA).
func dpdMulDir64(x, y uint64, mode RoundingDirection) uint64 {
	return DPDFromBID64(Mul64(BIDFromDPD64(x), BIDFromDPD64(y), mode))
}
