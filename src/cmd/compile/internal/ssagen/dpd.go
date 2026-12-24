// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ssagen

import (
	"internal/bid"

	"cmd/compile/internal/base"
	"cmd/compile/internal/ir"
	"cmd/compile/internal/ssa"
	"cmd/compile/internal/ssa/block"
	"cmd/compile/internal/ssa/ssaop"
	"cmd/compile/internal/types"
	"cmd/internal/obj"
)

// Decimal operators on targets whose native decimal encoding is DPD
// (ir.DecimalDPD, linux/ppc64le). There the decimal64 operators and most
// conversions become the generic DPD ops, which the back end lowers to the
// decimal floating-point instructions; the rest stay runtime calls
// (softDecimalOp64, softDecimalCall64). The decimal128 operators,
// comparisons, min and max, and conversions are generic ops that
// ssacompile's decimal expand pass turns into the same DPD ops. A DPD op takes
// and returns native encodings, so the only work around it is the XOR with
// the zero mask between the memory form and the native encoding, the same
// XOR the runtime calls have on BID targets;
// the optimizer cancels the pair of XORs between two operations. Every
// lowering below gives the result internal/bid's contract fixes, bit for bit
// once converted to BID; internal/bid's TestHardware checks that on the
// target. The contract's rules that the hardware meets by itself:
//
//   - the value, quantum, overflow, underflow and signed zeros of +, -, *
//     and / under round-half-even, which is FPSCR[DRN] = 0 (see below);
//   - NaN propagation: the first signaling NaN, else the first NaN, made
//     quiet with its sign and payload, and the canonical quiet NaN for an
//     invalid operation (decNumber's rule, which the POWER unit implements);
//   - Sub propagating a NaN y with y's own sign;
//   - comparisons by value with NaN unordered, -0 == +0;
//   - Widen, and Narrow of every operand but a NaN.
//
// What the hardware does differently, and the code here adds:
//
//   - DCTFIX converts a NaN to math.MinInt64, the contract to 0: a select
//     on the operand's NaN bits.
//   - DRDPQ keeps the low digits of a decimal128 NaN payload that does not
//     fit decimal64, the contract makes it zero: decimal expand's dpdNarrow
//     narrows a NaN in GPRs.
//   - There is no unsigned convert-from-fixed before ISA 3.1: uint64 to
//     decimal goes through decimal128 (see decimal expand's dpdFromUint64).
//   - Go's min and max are not instructions: dpdMinMax64, and decimal
//     expand's dpdMinMax128.
//
// Rounding. The arithmetic instructions round by FPSCR[DRN] and have no
// rounding-mode operand. Go relies on DRN being 0, round to nearest with
// ties to even, as it relies on FPSCR[RN] being 0 for float64: the kernel
// zeroes the FPSCR at exec, a new thread inherits its creator's, Go code
// never writes either field (the one FPSCR write in the tree, MOVFL F0,
// FPSCR in runtime/preempt_ppc64x.s, restores the value asynchronous
// preemption saved), and cgo callees that change the rounding mode and
// return without restoring it break float64 arithmetic just as they break
// decimal. internal/bid's TestDecimalRoundingMode reads FPSCR[DRN] on the
// target. Where an instruction has an explicit rounding-mode
// control, the conversions to integer use it (DRINTN with R=0, RMC=01,
// toward zero) because the language truncates there.

// dpdMask64 and dpdMask128 are the masks between the memory form and the
// native encoding (of the high word, for decimal128).
func (s *state) dpdMask64() *ssa.Value {
	return s.constInt64(types.Types[types.TUINT64], int64(bid.DPDZero64))
}

func (s *state) dpdMask128() *ssa.Value {
	return s.constInt64(types.Types[types.TUINT64], int64(bid.DPDZero128Hi))
}

// dpdIn64 returns the native encoding of the decimal64 a.
func (s *state) dpdIn64(a *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	return s.newValue2(ssaop.OpXor64, u64, s.newValue1(ssaop.OpCopy, u64, a), s.dpdMask64())
}

// dpdIn128 returns the native encoding of the decimal128 a, a value of
// type decimal128.
func (s *state) dpdIn128(a *ssa.Value) *ssa.Value {
	return s.newValue1(ssaop.OpDPDNative128, types.Types[types.TDECIMAL128], a)
}

// dpdOut64 returns the decimal64 of type t whose native encoding is x.
func (s *state) dpdOut64(t *types.Type, x *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	return s.newValue1(ssaop.OpCopy, t, s.newValue2(ssaop.OpXor64, u64, x, s.dpdMask64()))
}

// dpdOut128 returns the decimal128 of type t whose native encoding is x.
func (s *state) dpdOut128(t *types.Type, x *ssa.Value) *ssa.Value {
	return s.newValue1(ssaop.OpDPDMemory128, t, x)
}

// dpdWords returns the high and low words of the decimal128 x.
func (s *state) dpdWords(x *ssa.Value) (hi, lo *ssa.Value) {
	u64 := types.Types[types.TUINT64]
	return s.newValue1(ssaop.OpDecimal128Hi, u64, x), s.newValue1(ssaop.OpDecimal128Lo, u64, x)
}

// dpdMake returns the native decimal128 with the words hi and lo.
func (s *state) dpdMake(hi, lo *ssa.Value) *ssa.Value {
	return s.newValue2(ssaop.OpDecimal128Make, types.Types[types.TDECIMAL128], lo, hi)
}

// dpdConst128 returns the native decimal128 with the words hi and lo.
func (s *state) dpdConst128(hi, lo uint64) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	return s.dpdMake(s.constInt64(u64, int64(hi)), s.constInt64(u64, int64(lo)))
}

func (s *state) dpdTupleType() *types.Type {
	u64 := types.Types[types.TUINT64]
	return types.NewTuple(u64, u64)
}

var dpdArith = map[opAndType]ssaop.Op{
	{ir.OADD, types.TDECIMAL64}: ssaop.OpDPDAdd64,
	{ir.OSUB, types.TDECIMAL64}: ssaop.OpDPDSub64,
	{ir.OMUL, types.TDECIMAL64}: ssaop.OpDPDMul64,
	{ir.ODIV, types.TDECIMAL64}: ssaop.OpDPDDiv64,
	{ir.OEQ, types.TDECIMAL64}:  ssaop.OpDPDEq64,
	{ir.ONE, types.TDECIMAL64}:  ssaop.OpDPDEq64,
	{ir.OLT, types.TDECIMAL64}:  ssaop.OpDPDLess64,
	{ir.OLE, types.TDECIMAL64}:  ssaop.OpDPDLeq64,
}

// decimalOp64 is the operator op on decimal64 operands, with result type
// rt: on a DPD target the hardware's instructions, elsewhere integer fast
// paths with runtime calls for the general case. The decimal128 operators
// are generic ops, expanded by ssacompile's decimal expand pass.
func (s *state) decimalOp64(op ir.Op, rt *types.Type, x, y *ssa.Value) *ssa.Value {
	if !ir.DecimalDPD() {
		if ir.SoftwareDecimalFastPaths() &&
			base.Debug.DecimalInline != base.DecimalInlineFull && op != ir.OMIN && op != ir.OMAX {
			if r := s.bid64BelowFull(op, rt, x, y); r != nil {
				return r
			}
		}
		if rt.IsBoolean() && ir.SoftwareDecimalFastPaths() {
			return s.bidCompare(op, x, y)
		}
		if rt.Kind() == types.TDECIMAL64 && ir.SoftwareDecimalFastPaths() {
			switch op {
			case ir.OADD, ir.OSUB:
				return s.bidAddSub64(op, rt, x, y)
			case ir.OMUL:
				return s.bidMul64(rt, x, y)
			case ir.ODIV:
				return s.bidKernelOp64(op, rt, x, y)
			}
		}
		return s.softDecimalOp64(op, rt, x, y)
	}
	if op == ir.OMIN || op == ir.OMAX {
		return s.dpdMinMax64(op == ir.OMAX, rt, x, y)
	}
	dop, ok := dpdArith[opAndType{op, types.TDECIMAL64}]
	if !ok {
		s.Fatalf("unhandled decimal operator %v on %v", op, x.Type)
	}
	t := types.Types[types.TUINT64]
	if rt.IsBoolean() {
		t = rt
	}
	r := s.newValue2(dop, t, s.dpdIn64(x), s.dpdIn64(y))
	switch {
	case op == ir.ONE:
		return s.newValue1(ssaop.OpNot, rt, r)
	case rt.IsBoolean():
		return r
	}
	return s.dpdOut64(rt, r)
}

// dpdIsNaN reports whether the native word w holding the combination field
// is a NaN's: bits 58 to 62 are 11111 in DPD as in BID.
func (s *state) dpdIsNaN(w *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	m := s.constInt64(u64, int64(bid.NaN64))
	return s.newValue2(ssaop.OpEq64, types.Types[types.TBOOL], s.newValue2(ssaop.OpAnd64, u64, w, m), m)
}

func (s *state) dpdSignbit(w *ssa.Value) *ssa.Value {
	return s.newValue2(ssaop.OpLess64, types.Types[types.TBOOL], s.newValue1(ssaop.OpCopy, types.Types[types.TINT64], w), s.constInt64(types.Types[types.TINT64], 0))
}

func (s *state) dpdExponent64(w *ssa.Value) *ssa.Value {
	u64, i64 := types.Types[types.TUINT64], types.Types[types.TINT64]
	boolT := types.Types[types.TBOOL]
	shr := func(v *ssa.Value, n int64) *ssa.Value {
		return s.newValue2(ssaop.OpRsh64Ux64, u64, v, s.constInt64(u64, n))
	}
	and := func(v *ssa.Value, m int64) *ssa.Value {
		return s.newValue2(ssaop.OpAnd64, u64, v, s.constInt64(u64, m))
	}
	const combShift = 58
	g := and(shr(w, combShift), 31)
	first, second := shr(g, 3), and(shr(g, 1), 3)
	lead := s.newValue3(ssaop.OpCondSelect, u64, second, first,
		s.newValue2(ssaop.OpEq64, boolT, first, s.constInt64(u64, 3)))
	contBits := int64(8)
	cont := and(shr(w, combShift-contBits), 1<<contBits-1)
	e := s.newValue2(ssaop.OpOr64, u64, s.newValue2(ssaop.OpLsh64x64, u64, lead, s.constInt64(u64, contBits)), cont)
	return s.newValue1(ssaop.OpCopy, i64, e)
}

func (s *state) dpdMinMax64(isMax bool, rt *types.Type, x, y *ssa.Value) *ssa.Value {
	result := ssaMarker("dpdminmax") // one per lowering; see ssaMarker
	boolT := types.Types[types.TBOOL]
	xh, yh := s.dpdIn64(x), s.dpdIn64(y)
	nan := s.newValue2(ssaop.OpOrB, boolT, s.dpdIsNaN(xh), s.dpdIsNaN(yh))

	b := s.endBlock()
	b.Kind = block.BlockIf
	b.SetControl(nan)
	b.Likely = ssa.BranchUnlikely
	bNaN := s.f.NewBlock(block.BlockPlain)
	bNum := s.f.NewBlock(block.BlockPlain)
	bAfter := s.f.NewBlock(block.BlockPlain)

	b.AddEdgeTo(bNaN)
	s.startBlock(bNaN)
	s.vars[result] = s.dpdOut64(rt, s.newValue2(ssaop.OpDPDAdd64, types.Types[types.TUINT64], xh, yh))
	s.endBlock()
	bNaN.AddEdgeTo(bAfter)

	b.AddEdgeTo(bNum)
	s.startBlock(bNum)
	// For min, take y when y < x, or when they are equal and y is -0 and
	// x is +0. For max, swap the roles in both tests.
	eq := s.newValue2(ssaop.OpDPDEq64, boolT, xh, yh)
	var below, signs *ssa.Value
	sx, sy := s.dpdSignbit(xh), s.dpdSignbit(yh)
	if isMax {
		below = s.newValue2(ssaop.OpDPDLess64, boolT, xh, yh)
		signs = s.newValue2(ssaop.OpAndB, boolT, sx, s.newValue1(ssaop.OpNot, boolT, sy))
	} else {
		below = s.newValue2(ssaop.OpDPDLess64, boolT, yh, xh)
		signs = s.newValue2(ssaop.OpAndB, boolT, sy, s.newValue1(ssaop.OpNot, boolT, sx))
	}
	// Members of one cohort: equal, of one sign, with y's exponent the one
	// totalOrder wants. The exponents are read from the DPD words; two
	// infinities of one sign, whose words hold no exponent, give either.
	ex, ey := s.dpdExponent64(xh), s.dpdExponent64(yh)
	and2 := func(a, b *ssa.Value) *ssa.Value { return s.newValue2(ssaop.OpAndB, boolT, a, b) }
	or2 := func(a, b *ssa.Value) *ssa.Value { return s.newValue2(ssaop.OpOrB, boolT, a, b) }
	pos, neg := s.newValue1(ssaop.OpNot, boolT, sx), sx
	ySmaller := s.newValue2(ssaop.OpLess64, boolT, ey, ex)
	yLarger := s.newValue2(ssaop.OpLess64, boolT, ex, ey)
	// For min, y wins if totalOrder puts it first: the smaller exponent of
	// positive values, the larger of negative ones. For max, if it puts it
	// last.
	yWins := or2(and2(pos, ySmaller), and2(neg, yLarger))
	if isMax {
		yWins = or2(and2(pos, yLarger), and2(neg, ySmaller))
	}
	sameSign := s.newValue2(ssaop.OpEqB, boolT, sx, sy)
	cohort := and2(eq, and2(sameSign, yWins))
	pickY := s.newValue2(ssaop.OpOrB, boolT, below, s.newValue2(ssaop.OpOrB, boolT, s.newValue2(ssaop.OpAndB, boolT, eq, signs), cohort))
	u64 := types.Types[types.TUINT64]
	s.vars[result] = s.dpdOut64(rt, s.newValue3(ssaop.OpCondSelect, u64, yh, xh, pickY))
	s.endBlock()
	bNum.AddEdgeTo(bAfter)

	s.startBlock(bAfter)
	r := s.variable(result, rt)
	delete(s.vars, result)
	return r
}

// dpdConv64 converts v from the kind fk to the kind tk, where one of them
// is decimal64 and the other an integer kind, widened to TINT64 or TUINT64;
// smallUnsigned reports that v is an unsigned integer narrower than 64
// bits, zero-extended, and so a non-negative int64. tt is the result type,
// or the 64-bit integer type for an integer result. It returns nil for the
// conversions that stay runtime calls on a DPD target: those between
// decimal and binary floating point, which the hardware lacks. The
// conversions to and from uint64 are single ops on a target with unsigned
// conversions (ir.DecimalDPDUnsigned); elsewhere they go through
// decimal128, with its generic conversion ops, which the decimal expand
// pass lowers.
func (s *state) dpdConv64(v *ssa.Value, fk, tk types.Kind, smallUnsigned bool, tt *types.Type) *ssa.Value {
	i64 := types.Types[types.TINT64]
	d128 := types.Types[types.TDECIMAL128]
	switch {
	case fk == types.TINT64 || fk == types.TUINT64 && smallUnsigned:
		v = s.newValue1(ssaop.OpCopy, i64, v)
		return s.dpdOut64(tt, s.newValue1(ssaop.OpDPDFromInt64, types.Types[types.TUINT64], v))
	case fk == types.TUINT64 && ir.DecimalDPDUnsigned():
		return s.dpdOut64(tt, s.newValue1(ssaop.OpDPDFromUint64, types.Types[types.TUINT64], v))
	case tk == types.TUINT64 && fk == types.TDECIMAL64 && ir.DecimalDPDUnsigned():
		return s.newValue1(ssaop.OpDPDToUint64, tt, s.dpdIn64(v))
	case fk == types.TUINT64:
		// Exact in decimal128, then narrowed, which rounds once.
		return s.newValue1(ssaop.OpCvt128Dto64D, tt, s.newValue1(ssaop.OpCvtUint64to128D, d128, v))
	case tk == types.TUINT64 && fk == types.TDECIMAL64:
		// Widened first: the subtraction of 2^63 the conversion makes is
		// exact in decimal128, and would round in decimal64.
		return s.newValue1(ssaop.OpCvt128DtoUint64, tt, s.newValue1(ssaop.OpCvt64Dto128D, d128, v))
	case tk == types.TINT64 && fk == types.TDECIMAL64:
		// DCTFIX gives math.MinInt64 for a NaN and the contract 0.
		hi := s.dpdIn64(v)
		r := s.newValue1(ssaop.OpDPDToInt64, i64, hi)
		return s.newValue3(ssaop.OpCondSelect, i64, s.constInt64(i64, 0), r, s.dpdIsNaN(hi))
	}
	return nil
}

// DecimalConvCalls reports whether the conversion from the type from to the
// type to calls the runtime: whether it involves a decimal type and is not
// one that the DPD instructions do on a DPD target (dpdConv64, and decimal
// expand's dpdConv128).
func DecimalConvCalls(from, to *types.Type) bool {
	if !from.IsDecimal() && !to.IsDecimal() {
		return false
	}
	if !ir.DecimalDPD() {
		return true
	}
	return from.IsFloat() || to.IsFloat()
}

// dpdIntegralRMC and dpdQuantizeRMC give, for each rounding direction the
// instruction can take as an immediate, the R<<2 | RMC of Round To FP
// Integer Without Inexact (DRINTN) and the RMC of Quantize (DQUA) (Power
// ISA v3.1C, Book I, section 5.5.2, Figures 5.15 and 5.16). Quantize takes
// only the primary encoding; Round05Up is "round to prepare for shorter
// precision", which only FPSCR[DRN] selects. A direction missing here is
// left to the portable function.
var (
	dpdIntegralRMC = map[bid.RoundingDirection]int8{
		bid.RoundTiesToEven:     0<<2 | 0b00,
		bid.RoundTowardZero:     0<<2 | 0b01,
		bid.RoundTiesToAway:     0<<2 | 0b10,
		bid.RoundTowardPositive: 1<<2 | 0b00,
		bid.RoundTowardNegative: 1<<2 | 0b01,
		bid.RoundAwayFromZero:   1<<2 | 0b10,
	}
	dpdQuantizeRMC = map[bid.RoundingDirection]int8{
		bid.RoundTiesToEven: 0b00,
		bid.RoundTowardZero: 0b01,
		bid.RoundTiesToAway: 0b10,
	}
	// dpdDRN gives FPSCR[DRN] for each direction (section 5.5.2, and the
	// FPSCR's description in section 5.2.1): DRN alone selects Round05Up,
	// "round to prepare for shorter precision", and Quantize takes the
	// directions its RMC lacks from DRN.
	dpdDRN = map[bid.RoundingDirection]int8{
		bid.RoundTiesToEven:     0b000,
		bid.RoundTowardZero:     0b001,
		bid.RoundTowardPositive: 0b010,
		bid.RoundTowardNegative: 0b011,
		bid.RoundTiesToAway:     0b100,
		bid.RoundAwayFromZero:   0b110,
		bid.Round05Up:           0b111,
	}
)

// dpdDRNTable is dpdDRN as a word: the DRN of direction d in bits 3d+2 to
// 3d, and so 0, ties to even, for a d past Round05Up, as math/decimal's
// RoundingDirection.direction maps one.
var dpdDRNTable = func() (t int64) {
	for d, drn := range dpdDRN {
		t |= int64(drn) << (3 * d)
	}
	return t
}()

// dpdRounding is the decimal128 integral rounding (integral) or quantize
// of args, x then, for quantize, y, and the rounding direction last, on a
// DPD target: one DRINTNQ when the direction is a constant the instruction
// encodes, one DQUAQ in any direction, and otherwise a call of fallback,
// the portable function, with args. The instructions give the kernel's
// results: the value, the exponent (max(0, Q(x)) for DRINTN, Q(y) for
// DQUA), and the NaN that propagates, made quiet (sections 5.5.1 and
// 5.6.4), except DQUA's between two NaNs, below.
//
// DQUAQ takes ties to even, toward zero and ties away from zero from its
// RMC; any other direction, and one that is not a constant, from
// FPSCR[DRN] with RMC 0b11, DRN being set for that one instruction and
// cleared after (LoweredDQUAQDRN). The programming note on DFP Convert To
// Fixed (section 5.6.5.2) calls saving, modifying and restoring the FPSCR
// to change the rounding mode less efficient than an instruction's own
// rounding control; there is none for these directions, and setting DRN
// from a known 0 and clearing it saves nothing.
func (s *state) dpdRounding(n *ir.CallExpr, args []*ssa.Value, integral bool, fallback *obj.LSym) *ssa.Value {
	x, mode := args[0], args[len(args)-1]
	if x.Type.Kind() != types.TDECIMAL128 {
		return s.rtcall(fallback, true, []*types.Type{n.Type()}, args...)[0]
	}
	d128 := types.Types[types.TDECIMAL128]
	xn := s.dpdIn128(x)
	if integral {
		if rmc, ok := dpdIntegralRMC[bid.RoundingDirection(mode.AuxInt)]; ok && mode.Op == ssaop.OpConst8 {
			return s.dpdOut128(n.Type(), s.newValue1I(ssaop.OpDPDRoundToIntegral128, d128, int64(rmc), xn))
		}
		// A direction RMC does not encode, or one in a register: in the
		// rounding field (s390x) or FPSCR[DRN] (ppc64le).
		if mode.Op == ssaop.OpConst8 {
			return s.dpdOut128(n.Type(), s.newValue1I(ssaop.OpDPDRoundToIntegralDRN128, d128, int64(dpdDRN[bid.RoundingDirection(mode.AuxInt)]), xn))
		}
		return s.dpdOut128(n.Type(), s.newValue2(ssaop.OpDPDRoundToIntegralVarDRN128, d128, s.dpdVarDRN(mode), xn))
	}
	// DQUA's FRA is y, and between two NaNs it propagates FRA's unless
	// only FRB's is signaling (section 5.4.2). IBM Z's QUANTIZE does the
	// same with y its second operand and x its third: the second's NaN
	// unless only the third's is signaling (Principles of Operation,
	// SA22-7832-14, Figure 20-27, page 20-51). The kernel propagates
	// x's unless only y's is (ubdNaN2, the General Decimal Arithmetic
	// Specification's rule). They differ only when x and y are both NaNs
	// and both quiet or both signaling: there the result is x's NaN made
	// quiet, which is x with the signaling bit cleared, x being canonical.
	// The test runs only when y is a NaN, rare and usually ruled out by a
	// constant y.
	yn := s.dpdIn128(args[1])
	yh, _ := s.dpdWords(yn)
	var q *ssa.Value
	if mode.Op == ssaop.OpConst8 {
		d := bid.RoundingDirection(mode.AuxInt)
		if rmc, ok := dpdQuantizeRMC[d]; ok {
			q = s.newValue2I(ssaop.OpDPDQuantize128, d128, int64(rmc), xn, yn)
		} else {
			q = s.newValue2I(ssaop.OpDPDQuantizeDRN128, d128, int64(dpdDRN[d]), xn, yn)
		}
	} else {
		q = s.newValue3(ssaop.OpDPDQuantizeVarDRN128, d128, s.dpdVarDRN(mode), xn, yn)
	}
	u64 := types.Types[types.TUINT64]
	nanBits := s.constInt64(u64, int64(bid.NaN128Hi)) // combination 11111, in DPD as in BID
	yNotNaN := s.newValue2(ssaop.OpNeq64, types.Types[types.TBOOL], s.newValue2(ssaop.OpAnd64, u64, yh, nanBits), nanBits)
	return s.ubdEarlyExit(n.Type(), yNotNaN, s.dpdOut128(n.Type(), q), func() *ssa.Value {
		bl := types.Types[types.TBOOL]
		xh, xl := s.dpdWords(xn)
		qh, ql := s.dpdWords(q)
		sBit := s.constInt64(u64, int64(bid.SignalingBit128Hi))
		quietMask := ^bid.SignalingBit128Hi
		// x is a NaN of y's kind when xh's NaN bits are all set and its
		// signaling bit is y's: (xh&nan ^ nan) | (xh^yh)&s == 0.
		notNaN := s.newValue2(ssaop.OpXor64, u64, s.newValue2(ssaop.OpAnd64, u64, xh, nanBits), nanBits)
		otherKind := s.newValue2(ssaop.OpAnd64, u64, s.newValue2(ssaop.OpXor64, u64, xh, yh), sBit)
		useX := s.newValue2(ssaop.OpEq64, bl, s.newValue2(ssaop.OpOr64, u64, notNaN, otherKind), s.constInt64(u64, 0))
		xq := s.newValue2(ssaop.OpAnd64, u64, xh, s.constInt64(u64, int64(quietMask)))
		rh := s.newValue3(ssaop.OpCondSelect, u64, xq, qh, useX)
		rl := s.newValue3(ssaop.OpCondSelect, u64, xl, ql, useX)
		return s.dpdOut128(n.Type(), s.dpdMake(rh, rl))
	})
}

// dpdVarDRN returns the FPSCR[DRN] of the variable rounding direction
// mode, as MTFSF reads it: dpdDRNTable >> 3d & 7, into FPSCR bits 29:31,
// which are bits 34:32 of the doubleword. A direction outside the seven
// gives 0, RoundTiesToEven, as in the kernel.
func (s *state) dpdVarDRN(mode *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	d := s.newValue1(ssaop.OpZeroExt8to64, u64, mode)
	sh := s.newValue2(ssaop.OpAdd64, u64, d, s.newValue2(ssaop.OpLsh64x64, u64, d, s.constInt64(u64, 1)))
	drn := s.newValue2(ssaop.OpAnd64, u64, s.newValue2(ssaop.OpRsh64Ux64, u64, s.constInt64(u64, dpdDRNTable), sh), s.constInt64(u64, 7))
	return s.newValue2(ssaop.OpLsh64x64, u64, drn, s.constInt64(u64, 32))
}

// dpdArithOps are the decimal128 DPD ops of RoundingDirection's Add, Sub,
// Mul and Quo, in the order DPDArithDRN128's auxint numbers them.
var dpdArithOps = [...]ssaop.Op{ssaop.OpDPDAdd128, ssaop.OpDPDSub128, ssaop.OpDPDMul128, ssaop.OpDPDDiv128}

// dpdArithDir returns x op y in the rounding direction mode, op indexing
// dpdArithOps, for decimal128 on the DPD target: the instruction, with
// FPSCR[DRN] set before and cleared after unless mode is a constant
// RoundTiesToEven, for which it is the operator's.
func (s *state) dpdArithDir(t *types.Type, op int, x, y, mode *ssa.Value) *ssa.Value {
	return s.dpdOut128(t, s.dpdArithDirNative(op, s.dpdIn128(x), s.dpdIn128(y), mode))
}

// dpdArithDirNative is dpdArithDir on the native decimal128s xn and yn,
// with a native result.
func (s *state) dpdArithDirNative(op int, xn, yn, mode *ssa.Value) *ssa.Value {
	d128 := types.Types[types.TDECIMAL128]
	switch {
	case mode.Op == ssaop.OpConst8 && dpdDRN[bid.RoundingDirection(mode.AuxInt)] == 0:
		// RoundTiesToEven, or a direction outside the seven.
		return s.newValue2(dpdArithOps[op], d128, xn, yn)
	case mode.Op == ssaop.OpConst8:
		return s.newValue2I(ssaop.OpDPDArithDRN128, d128, int64(op<<3)|int64(dpdDRN[bid.RoundingDirection(mode.AuxInt)]), xn, yn)
	}
	return s.newValue3I(ssaop.OpDPDArithVarDRN128, d128, int64(op), s.dpdVarDRN(mode), xn, yn)
}

// dpdDirOp returns op in the rounding direction mode on a DPD target:
// opDRN with the direction's
// FPSCR[DRN] in auxint for a constant mode, opVar with it in a register
// otherwise, on the operand x, which is of type t, the result's.
func (s *state) dpdDirOp(t *types.Type, opDRN, opVar ssaop.Op, x, mode *ssa.Value) *ssa.Value {
	if mode.Op == ssaop.OpConst8 {
		return s.newValue1I(opDRN, t, int64(dpdDRN[bid.RoundingDirection(mode.AuxInt)]), x)
	}
	return s.newValue2(opVar, t, s.dpdVarDRN(mode), x)
}

// dpdQuoQuantize returns x / y rounded once, in the rounding direction
// mode, to the exponent of q, all decimal128, on a DPD target, or calls
// fallback, the portable function, with args.
//
// The quotient is rounded to the format's precision with Round05Up
// ("round to prepare for shorter precision"), which leaves an inexact
// result's last digit neither 0 nor 5, and then quantized to q in mode. A
// rounding that drops at least one more digit then decides as on the
// exact quotient: the dropped digits of an inexact quotient are neither
// zero nor exactly half, and are below, at or above half where the exact
// quotient's are. So the instructions round once, except where the
// quotient's exponent is q's and the quotient may be inexact: a quotient
// of 34 digits, or one at the least exponent, which may have lost digits
// to underflow. That case, and a NaN result, whose payload the kernel
// chooses by its own rules, call fallback. A quotient whose exponent is
// above q's and that is inexact has 34 digits, so quantizing it is
// invalid, a NaN, as the result does not fit; an exact one is quantized
// exactly.
func (s *state) dpdQuoQuantize(n *ir.CallExpr, x, y, q, mode *ssa.Value, fallback *obj.LSym) *ssa.Value {
	d128 := types.Types[types.TDECIMAL128]
	i64 := types.Types[types.TINT64]
	bl := types.Types[types.TBOOL]
	xn, yn, qn := s.dpdIn128(x), s.dpdIn128(y), s.dpdIn128(q)
	quo := s.newValue2I(ssaop.OpDPDArithDRN128, d128, 3<<3|int64(dpdDRN[bid.Round05Up]), xn, yn)
	var r *ssa.Value
	rmc, ok := dpdQuantizeRMC[bid.RoundingDirection(mode.AuxInt)]
	switch {
	case ok && mode.Op == ssaop.OpConst8 && !ir.DecimalDPDRoundingField():
		r = s.newValue2I(ssaop.OpDPDQuantize128, d128, int64(rmc), quo, qn)
	case mode.Op == ssaop.OpConst8:
		r = s.newValue2I(ssaop.OpDPDQuantizeDRN128, d128, int64(dpdDRN[bid.RoundingDirection(mode.AuxInt)]), quo, qn)
	default:
		r = s.newValue3(ssaop.OpDPDQuantizeVarDRN128, d128, s.dpdVarDRN(mode), quo, qn)
	}
	e := s.newValue1(ssaop.OpDPDExtractExp128, i64, quo)
	atQ := s.newValue2(ssaop.OpEq64, bl, e, s.newValue1(ssaop.OpDPDExtractExp128, i64, qn))
	// 34 digits: EXTRACT SIGNIFICANCE on s390x, DFP Test Significance on
	// ppc64le.
	var full *ssa.Value
	if ir.DecimalDPDRoundingField() {
		full = s.newValue2(ssaop.OpEq64, bl, s.newValue1(ssaop.OpDPDCoeffDigitLen128, i64, quo), s.constInt64(i64, 34))
	} else {
		full = s.newValue1I(ssaop.OpDPDHasDigits128, bl, 34, quo)
	}
	least := s.newValue2(ssaop.OpEq64, bl, e, s.constInt64(i64, 0))
	slow := s.newValue2(ssaop.OpAndB, bl, atQ, s.newValue2(ssaop.OpOrB, bl, full, least))
	slow = s.newValue2(ssaop.OpOrB, bl, slow, s.newValue1I(ssaop.OpDPDTestDataClass128, bl, 0x03, r))
	return s.ubdEarlyExit(n.Type(), s.newValue1(ssaop.OpNot, bl, slow), s.dpdOut128(n.Type(), r), func() *ssa.Value {
		return s.rtcall(fallback, true, []*types.Type{n.Type()}, x, y, q, mode)[0]
	})
}

// The decimal64 forms: dpdArithDir64, dpdRounding64 and dpdQuoQuantize64
// are dpdArithDir, dpdRounding and dpdQuoQuantize for decimal64, on both
// DPD targets. With rounding fields (ir.DecimalDPDRoundingField) every
// instruction takes the direction in its own field; on POWER a direction
// that DRINTN's or DQUA's rounding-mode control encodes is an immediate,
// and any other is FPSCR[DRN], set around the instruction.

// dpdArithOps64 are the decimal64 DPD ops of RoundingDirection's Add, Sub,
// Mul and Quo, in the order DPDArithDRN64's auxint numbers them.
var dpdArithOps64 = [...]ssaop.Op{ssaop.OpDPDAdd64, ssaop.OpDPDSub64, ssaop.OpDPDMul64, ssaop.OpDPDDiv64}

// dpdArithDir64 returns x op y in the rounding direction mode, op indexing
// dpdArithOps64, for decimal64: the operator's instruction for a constant
// RoundTiesToEven, and otherwise the instruction with the direction in its
// rounding field (s390x) or FPSCR[DRN] (ppc64le), or, when mode is not a
// constant, in the FPC's DFP rounding mode or FPSCR[DRN].
func (s *state) dpdArithDir64(t *types.Type, op int, x, y, mode *ssa.Value) *ssa.Value {
	return s.dpdOut64(t, s.dpdArithDirNative64(op, s.dpdIn64(x), s.dpdIn64(y), mode))
}

// dpdArithDirNative64 is dpdArithDir64 on the native decimal64s xn and yn,
// with a native result.
func (s *state) dpdArithDirNative64(op int, xn, yn, mode *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	switch {
	case mode.Op == ssaop.OpConst8 && dpdDRN[bid.RoundingDirection(mode.AuxInt)] == 0:
		return s.newValue2(dpdArithOps64[op], u64, xn, yn)
	case mode.Op == ssaop.OpConst8:
		return s.newValue2I(ssaop.OpDPDArithDRN64, u64, int64(op<<3)|int64(dpdDRN[bid.RoundingDirection(mode.AuxInt)]), xn, yn)
	}
	return s.newValue3I(ssaop.OpDPDArithVarDRN64, u64, int64(op), s.dpdVarDRN(mode), xn, yn)
}

// dpdRounding64 returns the decimal64 x rounded to an integral value
// (integral, y nil) or quantized to the exponent of y, in the rounding
// direction mode, of type t: FIDTR or QADTR on s390x, DRINTN or DQUA on
// ppc64le. The results are the kernel's, as for decimal128 (see
// dpdRounding), and the NaN between two NaNs is fixed up as there.
func (s *state) dpdRounding64(t *types.Type, x, y, mode *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	xn := s.dpdIn64(x)
	d := bid.RoundingDirection(mode.AuxInt)
	if y == nil {
		if rmc, ok := dpdIntegralRMC[d]; ok && mode.Op == ssaop.OpConst8 && !ir.DecimalDPDRoundingField() {
			return s.dpdOut64(t, s.newValue1I(ssaop.OpDPDRoundToIntegral64, u64, int64(rmc), xn))
		}
		return s.dpdOut64(t, s.dpdDirOp(u64, ssaop.OpDPDRoundToIntegralDRN64, ssaop.OpDPDRoundToIntegralVarDRN64, xn, mode))
	}
	yn := s.dpdIn64(y)
	var q *ssa.Value
	if rmc, ok := dpdQuantizeRMC[d]; ok && mode.Op == ssaop.OpConst8 && !ir.DecimalDPDRoundingField() {
		q = s.newValue2I(ssaop.OpDPDQuantize64, u64, int64(rmc), xn, yn)
	} else if mode.Op == ssaop.OpConst8 {
		q = s.newValue2I(ssaop.OpDPDQuantizeDRN64, u64, int64(dpdDRN[d]), xn, yn)
	} else {
		q = s.newValue3(ssaop.OpDPDQuantizeVarDRN64, u64, s.dpdVarDRN(mode), xn, yn)
	}
	nanBits := s.constInt64(u64, int64(bid.NaN64))
	yNotNaN := s.newValue1(ssaop.OpNot, types.Types[types.TBOOL], s.dpdIsNaN(yn))
	return s.ubdEarlyExit(t, yNotNaN, s.dpdOut64(t, q), func() *ssa.Value {
		// x's NaN made quiet when x is a NaN of y's kind (see dpdRounding).
		bl := types.Types[types.TBOOL]
		sBit := s.constInt64(u64, int64(bid.SignalingBit64))
		notNaN := s.newValue2(ssaop.OpXor64, u64, s.newValue2(ssaop.OpAnd64, u64, xn, nanBits), nanBits)
		otherKind := s.newValue2(ssaop.OpAnd64, u64, s.newValue2(ssaop.OpXor64, u64, xn, yn), sBit)
		useX := s.newValue2(ssaop.OpEq64, bl, s.newValue2(ssaop.OpOr64, u64, notNaN, otherKind), s.constInt64(u64, 0))
		quietMask := ^bid.SignalingBit64
		xq := s.newValue2(ssaop.OpAnd64, u64, xn, s.constInt64(u64, int64(quietMask)))
		return s.dpdOut64(t, s.newValue3(ssaop.OpCondSelect, u64, xq, q, useX))
	})
}

// dpdLeast16Digits64 is 10^15 at the exponent 0 in DPD, the least decimal64
// coefficient of 16 digits.
var dpdLeast16Digits64 = func() uint64 {
	x, _ := bid.Pack64(false, 1e15, 0)
	return bid.DPDFromBID64(x)
}()

// dpdQuoQuantize64 is dpdQuoQuantize for decimal64: the divide with
// Round05Up, then the quantize in mode, and a call of fallback with x, y,
// q and mode where the quotient's exponent is q's and it may be inexact
// (16 digits, or at the least exponent), or the result is a NaN. POWER has
// no instruction for the number of digits: a coefficient has 16 when,
// moved to the exponent 0 (biased 398, bid.Bias64) and made positive, it is
// at least 10^15.
func (s *state) dpdQuoQuantize64(n *ir.CallExpr, x, y, q, mode *ssa.Value, fallback *obj.LSym) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	i64 := types.Types[types.TINT64]
	bl := types.Types[types.TBOOL]
	xn, yn, qn := s.dpdIn64(x), s.dpdIn64(y), s.dpdIn64(q)
	quo := s.newValue2I(ssaop.OpDPDArithDRN64, u64, 3<<3|int64(dpdDRN[bid.Round05Up]), xn, yn)
	var r *ssa.Value
	if rmc, ok := dpdQuantizeRMC[bid.RoundingDirection(mode.AuxInt)]; ok && mode.Op == ssaop.OpConst8 && !ir.DecimalDPDRoundingField() {
		r = s.newValue2I(ssaop.OpDPDQuantize64, u64, int64(rmc), quo, qn)
	} else if mode.Op == ssaop.OpConst8 {
		r = s.newValue2I(ssaop.OpDPDQuantizeDRN64, u64, int64(dpdDRN[bid.RoundingDirection(mode.AuxInt)]), quo, qn)
	} else {
		r = s.newValue3(ssaop.OpDPDQuantizeVarDRN64, u64, s.dpdVarDRN(mode), quo, qn)
	}
	e := s.newValue1(ssaop.OpDPDExtractExp64, i64, quo)
	atQ := s.newValue2(ssaop.OpEq64, bl, e, s.newValue1(ssaop.OpDPDExtractExp64, i64, qn))
	var full *ssa.Value
	if ir.DecimalDPDRoundingField() {
		full = s.newValue2(ssaop.OpEq64, bl, s.newValue1(ssaop.OpDPDCoeffDigitLen64, i64, quo), s.constInt64(i64, bid.Precision64))
	} else {
		c := s.newValue1(ssaop.OpDPDAbsWord, u64, s.newValue2(ssaop.OpDPDInsertBiasedExp64, u64, s.constInt64(i64, bid.Bias64), quo))
		full = s.newValue2(ssaop.OpDPDLeq64, bl, s.constInt64(u64, int64(dpdLeast16Digits64)), c)
	}
	least := s.newValue2(ssaop.OpEq64, bl, e, s.constInt64(i64, 0))
	slow := s.newValue2(ssaop.OpAndB, bl, atQ, s.newValue2(ssaop.OpOrB, bl, full, least))
	slow = s.newValue2(ssaop.OpOrB, bl, slow, s.dpdIsNaN(r))
	return s.ubdEarlyExit(n.Type(), s.newValue1(ssaop.OpNot, bl, slow), s.dpdOut64(n.Type(), r), func() *ssa.Value {
		return s.rtcall(fallback, true, []*types.Type{n.Type()}, x, y, q, mode)[0]
	})
}

// The internal/bid functions that read a decimal128's DPD bits
// (dpd_class.go) are, on the DPD target, the DFP test instructions: their Go
// bodies are the portable definition the tests hold the instructions to.
// Each takes and returns the native DPD words as an internal/bid Uint128,
// {Hi, Lo}.

// dpdOfUint128 returns the native decimal128 in the internal/bid Uint128 v.
// dpdFromUint64Signed128 converts the uint64 x to decimal128 with a
// signed conversion (DCFFIXQ), exactly: x as an int64, plus 2^64 when that
// is negative, a sum exact in decimal128 with the exponent 0. It is the
// decimal expand pass's dpdFromUint64.
func (s *state) dpdFromUint64Signed128(x *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	i64 := types.Types[types.TINT64]
	d128 := types.Types[types.TDECIMAL128]
	a := s.newValue1(ssaop.OpDPDFromInt64To128, d128, s.newValue1(ssaop.OpCopy, i64, x))
	two64 := bid.DPDFromUBD128(bid.Uint128{Hi: 1})
	// mask is all ones when x ≥ 2^63, and selects between 2^64 and 0E+0.
	mask := s.newValue1(ssaop.OpCopy, u64, s.newValue2(ssaop.OpRsh64x64, i64, s.newValue1(ssaop.OpCopy, i64, x), s.constInt64(u64, 63)))
	ch := s.newValue2(ssaop.OpXor64, u64, s.constInt64(u64, int64(bid.DPDZero128Hi)),
		s.newValue2(ssaop.OpAnd64, u64, mask, s.constInt64(u64, int64(two64.Hi^bid.DPDZero128Hi))))
	cl := s.newValue2(ssaop.OpAnd64, u64, mask, s.constInt64(u64, int64(two64.Lo)))
	return s.newValue2(ssaop.OpDPDAdd128, d128, a, s.dpdMake(ch, cl))
}

func (s *state) dpdOfUint128(v *ssa.Value) *ssa.Value {
	u64 := types.Types[types.TUINT64]
	return s.dpdMake(s.newValue1I(ssaop.OpStructSelect, u64, 0, v), s.newValue1I(ssaop.OpStructSelect, u64, 1, v))
}

// dpdTestDataClass is DTSTDCQ: whether the Uint128 x is in one of the data
// classes of the mask dcm.
func (s *state) dpdTestDataClass(x *ssa.Value, dcm int8) *ssa.Value {
	return s.newValue1I(ssaop.OpDPDTestDataClass128, types.Types[types.TBOOL], int64(dcm), s.dpdOfUint128(x))
}

// dpdSameQuantum is DTSTEXQ: whether the Uint128s x and y have the same
// quantum.
func (s *state) dpdSameQuantum(x, y *ssa.Value) *ssa.Value {
	return s.newValue2(ssaop.OpDPDSameQuantum128, types.Types[types.TBOOL], s.dpdOfUint128(x), s.dpdOfUint128(y))
}

// dpdQuantumFinite is DXEXQ and DIEXQ: the Uint128 of 1 at the exponent of
// the finite Uint128 x, of type t.
func (s *state) dpdQuantumFinite(t *types.Type, x *ssa.Value) *ssa.Value {
	one := s.dpdConst128(bid.DPDZero128Hi, 1)
	return s.dpdUint128(t, s.newValue2(ssaop.OpDPDInsertExp128, types.Types[types.TDECIMAL128], s.dpdOfUint128(x), one))
}

// dpdUint128 returns the internal/bid Uint128 of type t holding the native
// decimal128 v.
func (s *state) dpdUint128(t *types.Type, v *ssa.Value) *ssa.Value {
	hi, lo := s.dpdWords(v)
	r := s.newValue0(ssaop.OpStructMake, t)
	r.AddArgs(hi, lo)
	return r
}

// dpdTestSign is the LT bit of DTSTDCQ with the mask dcm: whether the
// Uint128 x is negative.
func (s *state) dpdTestSign(x *ssa.Value, dcm int8) *ssa.Value {
	return s.newValue1I(ssaop.OpDPDTestSign128, types.Types[types.TBOOL], int64(dcm), s.dpdOfUint128(x))
}

// dpdCompare2 is op, a DCMPUQ or DTSTEXQ comparison, on the Uint128s x
// and y.
func (s *state) dpdCompare2(op ssaop.Op, x, y *ssa.Value) *ssa.Value {
	return s.newValue2(op, types.Types[types.TBOOL], s.dpdOfUint128(x), s.dpdOfUint128(y))
}
