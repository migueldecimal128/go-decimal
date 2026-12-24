// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build goexperiment.decimal

package bid_test

import (
	"errors"
	"fmt"
	"internal/bid"
	"maps"
	dec "math/decimal"
	"slices"
	"strconv"
	"strings"
)

// mathDecimalImpl runs every operation of the published vectors that a
// program can write through math/decimal, strconv or Go's operators and
// conversions, the way a program writes it, so that on a target with
// decimal instructions the run reaches the compiler's lowering of each one
// and not only the kernel behind it. -bid.vectors=mathdecimal runs the
// published vectors against it.
//
// The operations that take a rounding direction are the methods target's:
// each through its RoundingDirection method, with a constant receiver and
// a variable one. Where Go has another way to write one, that must give the
// same bits, or the run stops: at TiesToEven the conversions decimal64(n)
// and decimal64(x), and rounding to an integer as Trunc, Floor, Ceil, Round
// and RoundToEven in their directions. The others:
//
//   - remainder and modulo: Remainder and Mod;
//   - Reduce, SameQuantum, Quantum, Payload, NaNWithPayload and
//     SignalingNaNWithPayload;
//   - comparisons: the operators ==, < and <=, the three of them for the
//     ordering, and the min and max built-ins;
//   - the total order: TotalOrder;
//   - Class, IsNaN, IsSignaling, IsInf, IsFinite, IsZero, IsSubnormal and
//     Signbit;
//   - the unary operator -, Abs and Copysign;
//   - conversions: decimal128(x) to widen, decimal128(n) from an int64 or
//     uint64, int64(x) and uint64(x) after rd.ToIntegral in the direction
//     the vector names (none for RoundTowardZero, which the conversion does
//     itself), and float64(x) and float32(x) at TiesToEven;
//   - text: strconv.ParseDecimal at TiesToEven, and strconv.FormatDecimal
//     with 'A', the to-scientific-string form.
//
// math/decimal keeps every value canonical (BID64frombits and
// BID128frombits canonicalize), so an operation that copies bits, Abs,
// unary - and Copysign, goes to the kernel for a noncanonical operand; and
// strconv.FormatDecimal takes only a decimal128, and widening quiets a
// signaling NaN, so a decimal64 signaling NaN is written by the kernel.
//
// math/decimal reports no exceptions, so where a vector checks the status
// of a conversion to an integer or of parsing, the status is the kernel's;
// the result is the public operation's. A value out of an integer type's
// range, a NaN (strconv.ParseDecimal keeps neither the sign nor the payload
// of a NaN; see its documentation) and a numeral outside Go's syntax go to
// the kernel, as does every other operation (the total order, the
// encodings and the harness's own rounding), and the report counts them.
type mathDecimalImpl struct{ methodsImpl }

func init() {
	vecTargets["mathdecimal"] = mathDecimalImpl{}
}

// describe names the decimalinline setting the target was compiled at.
func (mathDecimalImpl) describe() (string, error) {
	s, err := operatorsImpl{}.describe()
	return strings.Replace(s, "operators", "math/decimal, strconv and Go's operators", 1), err
}

// mathDecimalTally counts the calls of each public operation, and of each
// case that went to the kernel instead.
var mathDecimalTally = map[string]int{}

// The operations, each through its public form for either width.

func pubUnary(f *format, x bits, op string, op64 func(decimal64) decimal64, op128 func(decimal128) decimal128) bits {
	mathDecimalTally[op]++
	if w64(f) {
		return opOut64(op64(opIn64(x)))
	}
	return opOut128(op128(opIn128(x)))
}

func pubBinary(f *format, x, y bits, op string, op64 func(a, b decimal64) decimal64, op128 func(a, b decimal128) decimal128) bits {
	mathDecimalTally[op]++
	if w64(f) {
		return opOut64(op64(opIn64(x), opIn64(y)))
	}
	return opOut128(op128(opIn128(x), opIn128(y)))
}

func pubPredicate(f *format, x bits, op string, p64 func(decimal64) bool, p128 func(decimal128) bool) bool {
	mathDecimalTally[op]++
	if w64(f) {
		return p64(opIn64(x))
	}
	return p128(opIn128(x))
}

func pubRelation(f *format, x, y bits, op string, r64 func(a, b decimal64) bool, r128 func(a, b decimal128) bool) bool {
	mathDecimalTally[op]++
	if w64(f) {
		return r64(opIn64(x), opIn64(y))
	}
	return r128(opIn128(x), opIn128(y))
}

func (mathDecimalImpl) rem(f *format, x, y bits) bits {
	return pubBinary(f, x, y, "Remainder", dec.Remainder[decimal64], dec.Remainder[decimal128])
}
func (mathDecimalImpl) mod(f *format, x, y bits) bits {
	return pubBinary(f, x, y, "Mod", dec.Mod[decimal64], dec.Mod[decimal128])
}
func (mathDecimalImpl) reduce(f *format, x bits) bits {
	return pubUnary(f, x, "Reduce", dec.Reduce[decimal64], dec.Reduce[decimal128])
}
func (mathDecimalImpl) sameQuantum(f *format, x, y bits) bool {
	return pubRelation(f, x, y, "SameQuantum", dec.SameQuantum[decimal64], dec.SameQuantum[decimal128])
}
func (mathDecimalImpl) quantum(f *format, x bits) bits {
	return pubUnary(f, x, "Quantum", dec.Quantum[decimal64], dec.Quantum[decimal128])
}
func (mathDecimalImpl) payload(f *format, x bits) bits {
	return pubUnary(f, x, "Payload", dec.Payload[decimal64], dec.Payload[decimal128])
}
func (mathDecimalImpl) nanWithPayload(f *format, p bits, signaling bool) bits {
	if signaling {
		return pubUnary(f, p, "SignalingNaNWithPayload", dec.SignalingNaNWithPayload[decimal64], dec.SignalingNaNWithPayload[decimal128])
	}
	return pubUnary(f, p, "NaNWithPayload", dec.NaNWithPayload[decimal64], dec.NaNWithPayload[decimal128])
}

func (mathDecimalImpl) min(f *format, x, y bits) bits {
	return pubBinary(f, x, y, "min", func(a, b decimal64) decimal64 { return min(a, b) }, func(a, b decimal128) decimal128 { return min(a, b) })
}
func (mathDecimalImpl) max(f *format, x, y bits) bits {
	return pubBinary(f, x, y, "max", func(a, b decimal64) decimal64 { return max(a, b) }, func(a, b decimal128) decimal128 { return max(a, b) })
}
func (mathDecimalImpl) equal(f *format, x, y bits) bool {
	return pubRelation(f, x, y, "==", func(a, b decimal64) bool { return a == b }, func(a, b decimal128) bool { return a == b })
}
func (mathDecimalImpl) less(f *format, x, y bits) bool {
	return pubRelation(f, x, y, "<", func(a, b decimal64) bool { return a < b }, func(a, b decimal128) bool { return a < b })
}
func (mathDecimalImpl) lessEqual(f *format, x, y bits) bool {
	return pubRelation(f, x, y, "<=", func(a, b decimal64) bool { return a <= b }, func(a, b decimal128) bool { return a <= b })
}

// compare orders x and y with the operators <, == and >, as a program
// does; none of them holds when the operands are unordered.
func (mathDecimalImpl) compare(f *format, x, y bits) (int, bool) {
	mathDecimalTally["< == >"]++
	var lt, eq, gt bool
	if w64(f) {
		a, b := opIn64(x), opIn64(y)
		lt, eq, gt = a < b, a == b, a > b
	} else {
		a, b := opIn128(x), opIn128(y)
		lt, eq, gt = a < b, a == b, a > b
	}
	switch {
	case lt && !eq && !gt:
		return -1, true
	case eq && !lt && !gt:
		return 0, true
	case gt && !lt && !eq:
		return 1, true
	case !lt && !eq && !gt:
		return 0, false
	}
	panic(fmt.Sprintf("mathdecimal: <, == and > give %v, %v and %v", lt, eq, gt))
}

func (mathDecimalImpl) isNaN(f *format, x bits) bool {
	return pubPredicate(f, x, "IsNaN", dec.IsNaN[decimal64], dec.IsNaN[decimal128])
}
func (mathDecimalImpl) isSignaling(f *format, x bits) bool {
	return pubPredicate(f, x, "IsSignaling", dec.IsSignaling[decimal64], dec.IsSignaling[decimal128])
}
func (mathDecimalImpl) isInf(f *format, x bits) bool {
	return pubPredicate(f, x, "IsInf", func(a decimal64) bool { return dec.IsInf(a, 0) }, func(a decimal128) bool { return dec.IsInf(a, 0) })
}
func (mathDecimalImpl) isFinite(f *format, x bits) bool {
	return pubPredicate(f, x, "IsFinite", dec.IsFinite[decimal64], dec.IsFinite[decimal128])
}
func (mathDecimalImpl) isZero(f *format, x bits) bool {
	return pubPredicate(f, x, "IsZero", dec.IsZero[decimal64], dec.IsZero[decimal128])
}
func (mathDecimalImpl) isSubnormal(f *format, x bits) bool {
	return pubPredicate(f, x, "IsSubnormal", dec.IsSubnormal[decimal64], dec.IsSubnormal[decimal128])
}
func (mathDecimalImpl) signbit(f *format, x bits) bool {
	return pubPredicate(f, x, "Signbit", dec.Signbit[decimal64], dec.Signbit[decimal128])
}

func (k mathDecimalImpl) neg(f *format, x bits) bits {
	if !k.methodsImpl.isCanonical(f, x) {
		mathDecimalTally["unary - noncanonical: kernel"]++
		return k.methodsImpl.neg(f, x)
	}
	return pubUnary(f, x, "unary -", func(a decimal64) decimal64 { return -a }, func(a decimal128) decimal128 { return -a })
}
func (k mathDecimalImpl) abs(f *format, x bits) bits {
	if !k.methodsImpl.isCanonical(f, x) {
		mathDecimalTally["Abs noncanonical: kernel"]++
		return k.methodsImpl.abs(f, x)
	}
	return pubUnary(f, x, "Abs", dec.Abs[decimal64], dec.Abs[decimal128])
}
func (k mathDecimalImpl) copySign(f *format, x, s bits) bits {
	if !k.methodsImpl.isCanonical(f, x) || !k.methodsImpl.isCanonical(f, s) {
		mathDecimalTally["Copysign noncanonical: kernel"]++
		return k.methodsImpl.copySign(f, x, s)
	}
	return pubBinary(f, x, s, "Copysign", dec.Copysign[decimal64], dec.Copysign[decimal128])
}

func (mathDecimalImpl) totalOrder(f *format, x, y bits) bool {
	return pubRelation(f, x, y, "TotalOrder", dec.TotalOrder[decimal64], dec.TotalOrder[decimal128])
}

// class is math/decimal's Class, whose constants are in intelClass's order.
func (mathDecimalImpl) class(f *format, x bits) int {
	mathDecimalTally["Class"]++
	if w64(f) {
		return int(dec.Class(opIn64(x)))
	}
	return int(dec.Class(opIn128(x)))
}

func (mathDecimalImpl) widen(x bits) bits {
	mathDecimalTally["decimal128(x)"]++
	return opOut128(decimal128(opIn64(x)))
}

// mathDecimalSame returns the method's result, a, after checking that the
// other way Go has to write the operation gave the same bits, b.
func mathDecimalSame(op string, a, b bits) bits {
	mathDecimalTally[op]++
	if a != b {
		panic(fmt.Sprintf("mathdecimal: the method gives %#x, %s %#x", a, op, b))
	}
	return a
}

func (k mathDecimalImpl) int64To(f *format, n int64, m bid.RoundingDirection) bits {
	if !w64(f) {
		mathDecimalTally["decimal128(int64)"]++
		return opOut128(decimal128(n))
	}
	r := k.methodsImpl.int64To(f, n, m)
	if m != bid.RoundTiesToEven {
		return r
	}
	return mathDecimalSame("decimal64(int64)", r, opOut64(decimal64(n)))
}
func (k mathDecimalImpl) uint64To(f *format, n uint64, m bid.RoundingDirection) bits {
	if !w64(f) {
		mathDecimalTally["decimal128(uint64)"]++
		return opOut128(decimal128(n))
	}
	r := k.methodsImpl.uint64To(f, n, m)
	if m != bid.RoundTiesToEven {
		return r
	}
	return mathDecimalSame("decimal64(uint64)", r, opOut64(decimal64(n)))
}
func (k mathDecimalImpl) narrow(x bits, m bid.RoundingDirection) bits {
	r := k.methodsImpl.narrow(x, m)
	if m != bid.RoundTiesToEven {
		return r
	}
	return mathDecimalSame("decimal64(x)", r, opOut64(decimal64(opIn128(x))))
}

// roundToIntegral is rd.ToIntegral, and in five directions also the
// function of math/decimal that rounds that way.
func (k mathDecimalImpl) roundToIntegral(f *format, x bits, m bid.RoundingDirection) bits {
	r := k.methodsImpl.roundToIntegral(f, x, m)
	var name string
	var f64 func(decimal64) decimal64
	var f128 func(decimal128) decimal128
	switch m {
	case bid.RoundTowardZero:
		name, f64, f128 = "Trunc", dec.Trunc[decimal64], dec.Trunc[decimal128]
	case bid.RoundTowardNegative:
		name, f64, f128 = "Floor", dec.Floor[decimal64], dec.Floor[decimal128]
	case bid.RoundTowardPositive:
		name, f64, f128 = "Ceil", dec.Ceil[decimal64], dec.Ceil[decimal128]
	case bid.RoundTiesToAway:
		name, f64, f128 = "Round", dec.Round[decimal64], dec.Round[decimal128]
	case bid.RoundTiesToEven:
		name, f64, f128 = "RoundToEven", dec.RoundToEven[decimal64], dec.RoundToEven[decimal128]
	default:
		return r
	}
	if w64(f) {
		return mathDecimalSame(name, r, opOut64(f64(opIn64(x))))
	}
	return mathDecimalSame(name, r, opOut128(f128(opIn128(x))))
}

// toIntegralFor is x rounded to an integer in direction m, as rd.ToIntegral
// with a constant receiver; RoundTowardZero is left to the conversion.
func toIntegralFor[D dec.Decimal](x D, m bid.RoundingDirection) D {
	if m == bid.RoundTowardZero {
		return x
	}
	return constUnary(m, x, "toIntegral")
}

func (k mathDecimalImpl) int64From(f *format, x bits, m bid.RoundingDirection) (int64, bid.Status) {
	v, st := k.methodsImpl.int64From(f, x, m)
	if st&(bid.Invalid|bid.Overflow) != 0 {
		mathDecimalTally["int64(x) out of range: kernel"]++
		return v, st
	}
	mathDecimalTally["int64(x)"]++
	if w64(f) {
		return int64(toIntegralFor(opIn64(x), m)), st
	}
	return int64(toIntegralFor(opIn128(x), m)), st
}
func (k mathDecimalImpl) uint64From(f *format, x bits, m bid.RoundingDirection) (uint64, bid.Status) {
	v, st := k.methodsImpl.uint64From(f, x, m)
	if st&(bid.Invalid|bid.Overflow) != 0 {
		mathDecimalTally["uint64(x) out of range: kernel"]++
		return v, st
	}
	mathDecimalTally["uint64(x)"]++
	if w64(f) {
		return uint64(toIntegralFor(opIn64(x), m)), st
	}
	return uint64(toIntegralFor(opIn128(x), m)), st
}

func (k mathDecimalImpl) float64From(f *format, x bits, m bid.RoundingDirection) float64 {
	if m != bid.RoundTiesToEven {
		mathDecimalTally["float64(x) directed: kernel"]++
		return k.methodsImpl.float64From(f, x, m)
	}
	mathDecimalTally["float64(x)"]++
	if w64(f) {
		return float64(opIn64(x))
	}
	return float64(opIn128(x))
}
func (k mathDecimalImpl) float32From(f *format, x bits, m bid.RoundingDirection) float32 {
	if m != bid.RoundTiesToEven {
		mathDecimalTally["float32(x) directed: kernel"]++
		return k.methodsImpl.float32From(f, x, m)
	}
	mathDecimalTally["float32(x)"]++
	if w64(f) {
		return float32(opIn64(x))
	}
	return float32(opIn128(x))
}

// parse reads s with strconv.ParseDecimal. The status is the kernel's,
// and strconv's error must agree with it: ErrRange exactly when the
// kernel overflows.
func (k mathDecimalImpl) parse(f *format, s string, m bid.RoundingDirection) (bits, bid.Status) {
	r, st := k.methodsImpl.parse(f, s, m)
	switch {
	case m != bid.RoundTiesToEven:
		mathDecimalTally["ParseDecimal directed: kernel"]++
		return r, st
	case st&bid.Syntax != 0:
		mathDecimalTally["ParseDecimal syntax error: kernel"]++
		return r, st
	case strings.Contains(strings.ToLower(s), "nan"):
		mathDecimalTally["ParseDecimal NaN: kernel"]++
		return r, st
	}
	d, err := strconv.ParseDecimal(s, f.width)
	var ne *strconv.NumError
	if err != nil && (!errors.As(err, &ne) || ne.Err != strconv.ErrRange) {
		// The kernel reads GDA's numerals; Go's syntax is narrower.
		mathDecimalTally["ParseDecimal not Go syntax: kernel"]++
		return r, st
	}
	if (err != nil) != (st&bid.Overflow != 0) {
		panic(fmt.Sprintf("mathdecimal: strconv.ParseDecimal(%q, %d) reports %v; the kernel's status is %s", s, f.width, err, statusString(st)))
	}
	mathDecimalTally["ParseDecimal"]++
	if w64(f) {
		return opOut64(decimal64(d)), st
	}
	return opOut128(d), st
}

// appendTo writes x with strconv.FormatDecimal's 'A', the General Decimal
// Arithmetic specification's to-scientific-string.
func (k mathDecimalImpl) appendTo(f *format, x bits) string {
	if w64(f) && k.methodsImpl.isSignaling(f, x) {
		mathDecimalTally["FormatDecimal decimal64 sNaN: kernel"]++
		return k.methodsImpl.appendTo(f, x)
	}
	mathDecimalTally["FormatDecimal 'A'"]++
	if w64(f) {
		return strconv.FormatDecimal(decimal128(opIn64(x)), 'A', -1, 64)
	}
	return strconv.FormatDecimal(opIn128(x), 'A', -1, 128)
}

// report gives the methods target's table and the calls of each public
// operation, then the cases that went to the kernel.
func (k mathDecimalImpl) report() string {
	var sb strings.Builder
	sb.WriteString(k.methodsImpl.report())
	sb.WriteString("\npublic operations:")
	ops := slices.Sorted(maps.Keys(mathDecimalTally))
	for _, kernelCases := range []bool{false, true} {
		for _, op := range ops {
			if strings.HasSuffix(op, ": kernel") == kernelCases {
				fmt.Fprintf(&sb, "\n    %-38s %d", op, mathDecimalTally[op])
			}
		}
		if !kernelCases {
			sb.WriteString("\nto the kernel instead:")
		}
	}
	return sb.String()
}
