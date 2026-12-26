# Hardware decimal floating-point code generation for Go on POWER and IBM Z

As of 2026-12-26. Copy of the Claude Doc at https://claude.ai/artifact/FetXQ1R95CtaPDqwWrjvjt.

## Overview and scope

linux/ppc64le and linux/s390x are the two Go targets with hardware decimal floating point (DFP), and the only ones where math/decimal compiles to DFP instructions. On every other target, decimals are software: inline integer fast paths plus calls into internal/bid’s kernel (amd64, arm64), or runtime calls (the rest).

This reference describes the compiler in the migueldecimal128/go-decimal fork at branch issue61-rd-methods-ppc64le (head fb58f3bb87, 2026-12-23), which carries the work toward golang/go#19787. It covers the parts of the back end that differ between these two targets and the others: register model, calling convention, SSA ops and rules, the decimal expand pass, code generation and the assembler.

|  | linux/ppc64le | linux/s390x |
| --- | --- | --- |
| Byte order | little-endian | big-endian |
| Decimal encoding in registers | DPD ([Power ISA v3.1C](https://files.openpowerfoundation.org/s/AKX2KtLkwCXxEaC) Book I, ch. 5) | DPD ([z/Architecture Principles of Operation SA22-7832-14](https://www.ibm.com/docs/en/module_1678991624569/pdf/SA22-7832-14.pdf), ch. 20) |
| Minimum ISA for DFP code | POWER8 (GOPPC64=power8, Go’s default) | z13 (all DFP facilities used unconditionally) |
| decimal128 register | even/odd FPR pair F2n:F2n+1 | FPR pair Fn:Fn+2 |
| Rounding direction | FPSCR\[DRN\], plus a 2-bit RMC field on Quantize, Reround and Round To FP Integer only | a 4-bit M3/M4 rounding-method field on every rounding instruction |
| Software fallback | GOEXPERIMENT=decimalsoft | GOEXPERIMENT=decimalsoft |

With GOEXPERIMENT=decimalsoft, both targets drop DFP and take the software path that amd64 and arm64 use: XBD decimal64, UBD decimal128, and inline UBD fast paths.

## Compiler pipeline

A decimal operation on these targets passes through the same SSA phases as any other Go code; three places are decimal-specific: ssagen’s emitters, the decimal expand pass, and the target lowering rules. The diagram below shows the order (pass names as in ssacompile/compile.go).

![Decimal operations reach DFP instructions through decimal expand and the lowering rules](pipeline.svg)

Two representations meet in the pipeline:

- **Memory form.** A decimal variable in memory holds its native DPD encoding XORed with the encoding of 0E+0 (bid.DPDZero64 = 0x2238000000000000, bid.DPDZero128Hi = 0x2208000000000000 on the high word). The Go zero value is therefore +0E+0, as on BID targets.
- **Native form.** DFP instructions take and give plain DPD. Every DPD op is wrapped in the zero-mask XOR (DPDNative128 and DPDMemory128 for a whole decimal128, an Xor64 for decimal64 or a single word). Rewrite rules cancel the XOR between two DFP operations, and the decimal phi form pass makes them cancel across loop iterations too.

Decimal128 stays one SSA value from ssagen to code generation (types.Decimal128Whole). It is not decomposed into two uint64 words as it is on software targets; register allocation puts it in a pair register.

## Register-pair allocation and changes to the base compiler

A whole decimal128 lives in an allocator-only pair register that shares storage with two FPRs. The register allocator learned one general idea for this, registers that share storage (aliases), and everything else follows from it. Where a target puts no decimal128 in pairs, the allocator takes its old paths, and std’s assembly is unchanged on amd64, arm64, ppc64le and s390x (checked when each change landed, per the commit messages of bacc37879f, 9162d647c4 and 3556a32202).

### How a pair register is represented

| Piece | Where | What it holds |
| --- | --- | --- |
| Pair registers in the register list | PPC64Ops.go, S390XOps.go | ppc64le P0–P15 (Pn = F2n:F2n+1); s390x P0, P1, P4, P5, P8, P9, P12, P13 (Pn = Fn:Fn+2) |
| ssabase.RegPair | ssa/ssabase/location.go | Reg (the pair), High and Low (the FPRs of the high and low words); the DFP instruction names the pair by High |
| Register.Pair, ObjNum −1 | ssa/ssabase/location.go | marks a pair register; it has no obj register number |
| Config.RegPairs | ssa/config.go | the pairs of the target, emitted by the generator (ssa/\_gen/main.go); nil elsewhere |
| Config.RegAliases | ssa/config.go | for each register, the registers sharing its storage: a pair’s two halves, or a half’s pair |
| Config.Decimal128RegMask | ssa/config.go | the registers a decimal128 may take; empty turns the pair logic off |
| Value.PairRegs, Config.PairContaining | ssa/value.go, ssa/config.go | the two obj registers of a value’s pair; the pair containing a half |

Reg, Reg0, Reg1, RegTmp, ResultReg, ObjRegForAbiReg and DWARF location lists stop with a fatal error on a pair register. Code not written for pairs therefore cannot move or describe only one half by accident.

The two targets lay their pairs out differently. On ppc64le the halves are adjacent and pairs never overlap. On s390x the halves are two apart, so pairs interleave (P0 = F0:F2, P1 = F1:F3), and the RegPair fields are named High and Low rather than even and odd.

### Allocation inside a block

All of it rests on closure(m): the registers in m plus every register sharing storage with one of them (regalloc.go).

1. A pair register is allocatable only if both its halves are. If the target or the function reserves a half, the pair is removed.
2. A register is free for a value only if no register in its closure holds a value (freeFor). The nospill set, the temporaries in use and the desired-register avoid set are tested through the same closure.
3. Taking a register evicts every value in a conflicting register. The candidate is weighed by the nearest next use among all of them, not just its own occupant.
4. A clobber frees the registers that share storage with each clobbered register.
5. preferHalfTaken: a scalar FPR value prefers a free register whose pair partner is already taken, so whole pairs stay free for decimal128 values.
6. assignReg stops with a fatal error if a register that shares storage with the target holds a value.

### Edge shuffles

On a merge edge, the shuffle code (edgeState) moves values into the registers the successor expects. With aliases:

- Writing a register erases the contents of every register sharing its storage (eraseConflicts).
- A destination is written only if that loses no value (blockedByAlias). A value is lost when all its copies sit in the registers written.
- To break a cycle, the value that actually blocks the destination is copied away (blocker); it may be in an aliasing register. The temporary must not share storage with the destination or overwrite another copy of a value held there. Otherwise two blockers of one pair can trade places forever.
- findRegForAliased chooses the temporary, preferring a register whose whole closure is (1) unused, (2) holding only copies and no final value, (3) holding only copies, (4) holding only rematerializable values, (5) else the fewest values to lose, which are spilled first. The old findRegFor runs when no pair register is a candidate or holds a value.

### Checks and tests

With -d=ssa/check/on, checkRegState verifies the state between instructions: regs, used and values\[\].Regs agree, no two values sit in conflicting registers, and a decimal128 is only in Decimal128RegMask. After each edge shuffle, the check confirms every destination holds its value and no two aliasing registers both hold one. ssacompile/regalloc\_pair\_test.go (865 lines) runs the allocation tests on the ppc64le and s390x configurations, the second exercising interleaved pairs.

### Upstream impact

The changes to shared compiler code fall into two groups that can be reviewed separately: general support for registers that share storage, and decimal-specific code. Only the second depends on decimals; the first is inert on a target whose Decimal128RegMask is empty.

| Group | What it adds | Files | Effect where unused |
| --- | --- | --- | --- |
| Register aliasing (general) | registers that share storage: pair registers from the generator, Config.RegPairs and RegAliases, alias-aware allocation and edge shuffles, alias-aware DWARF location tracking and pieces | ssa/\_gen/main.go, ssa/config.go, ssa/ssabase/location.go, ssa/value.go, ssa/op.go, ssacompile/regalloc.go (+446/−76 lines in bacc37879f, 9162d647c4, 3556a32202), ssa/debug.go, ssa/ssadebug/debug.go | off unless a target fills Decimal128RegMask; std’s assembly unchanged on amd64, arm64, ppc64le and s390x |
| Decimal-specific | decimal types in the ABI, whole decimal128 values through call expansion and decomposition, the decimal expand and decimal phi form passes, the ssagen DPD emitters and intrinsics, reflect’s matching assignment | types/size.go, ir/decimal.go, abi/abiutils.go, ssacompile/expand\_calls.go, decompose.go, softdecimal.go, ssa/\_gen/dec.rules, ssacompile/decimalexpand\*.go, decimalphi.go, ssagen/dpd.go, ssagen/intrinsics.go, reflect | reached only by code that uses decimals, except the s390x float-register order under GOEXPERIMENT=decimal (see s390x target) |
| Target back ends | DFP ops, lowering rules, code generation, assembler instructions | PPC64Ops.go, PPC64.rules, S390XOps.go, S390X.rules, ppc64/ssa.go, s390x/ssa.go, s390x/dfp.go, cmd/internal/obj/ppc64, cmd/internal/obj/s390x | ppc64 and s390x only |

### Target-independent changes, by file

| Area | File | Change |
| --- | --- | --- |
| Target predicates | types/size.go, ir/decimal.go | DecimalDFP, DecimalInFPRs, Decimal128Whole, DecimalFPRHoles, DecimalFPRPartnerFirst; DecimalDPD, DecimalDPDUnsigned, DecimalDPDRoundingField, SoftwareDecimalFastPaths |
| Calling convention | abi/abiutils.go | decimals in FPRs; decimal128 in an even/odd pair (ppc64le) or the first fully free Fn:Fn+2 pair (s390x, SetDecimalFPRHoles); WholeInPair, RegisterValueTypes, NumRegisterValues |
| Call expansion | ssacompile/expand\_calls.go | a WholeInPair value stays whole: one OpArgFloatReg per incoming decimal128, one register spec per call input, output and result; SelectN counts values |
| Decomposition | ssacompile/decompose.go, ssa/\_gen/dec.rules, ssacompile/softdecimal.go | decimal128 is not split into words where Decimal128Whole |
| New passes | ssacompile/decimalexpand\*.go, decimalphi.go | decimal expand (generic decimal128 ops to target code); decimal phi form (loop-carried values kept native) |
| SSA data structures | ssa/config.go, value.go, op.go, ssabase/location.go, ssa/\_gen/main.go | RegPairs, RegAliases, Decimal128RegMask, RegPair, Register.Pair, PairRegs, pair-safe objNum |
| Register allocation | ssacompile/regalloc.go | aliases throughout allocation and edge shuffles, as above |
| Debug information | ssa/debug.go, ssa/ssadebug/debug.go | a variable in a pair is two 8-byte DWARF pieces in memory order (low first on ppc64le, high first on s390x); writing a register drops variables in aliasing registers; PopulateABIInRegArgOps walks values, not ABI registers |
| ssagen | ssagen/dpd.go, intrinsics.go | DPD emitters for decimal64 and the math/decimal intrinsics; mask helpers (dpdIn128, dpdOut128) |
| reflect | reflect (decimalInFPRs) | reflect.Call and MakeFunc use the same FPR and pair assignment as the compiler |

One known gap: applyRewrite frees named values without removing their names, so a later pass can reuse an ID under a stale name. BuildFuncDebug now ignores a name whose value cannot hold the slot; removing the names at the source changes stack-slot sharing on every target and is left for separate work.

## ppc64le target

Generated code must run on POWER8 (GOPPC64=power8, Go’s default; ISA v2.07). Every DFP instruction the compiler emits dates from ISA v2.05 (POWER6) or v2.06 (POWER7), so no decimal lowering needs a GOPPC64 check. Instructions from v3.0 (POWER9) or v3.1 (POWER10) would need a POWER8 fallback.

| Item | Value | Where |
| --- | --- | --- |
| ISA levels | power8 (default), power9, power10 | internal/buildcfg |
| Integer argument registers | R3–R10, R14–R17 | PPC64Ops.go ParamIntRegNames |
| Float and decimal argument registers | F1–F12 | PPC64Ops.go ParamFloatRegNames |
| decimal64 in registers | one FPR, like float64 | abi/abiutils.go |
| decimal128 in registers | even/odd FPR pair F2n:F2n+1, high word in F2n | abi/abiutils.go, PPC64Ops.go |
| decimal128 in memory | low word at +0, high word at +8 | PPC64.rules (Load, Store, PairLoad) |
| Pair registers | P0–P15, allocator-only | PPC64Ops.go regNamesPPC64 |

### Calling convention for decimals

ABIInternal passes a decimal128 as the ELFv2 ABI passes a quad-precision decimal: in an even/odd FPR pair. Float register index i is F(i+1), so an even register has an odd index, and the assigner skips one FPR when the next free one is odd. The two parts are listed low word first, so the low word goes to the odd register and the high word to the even one. A decimal64 takes the next FPR, as a float64 does.

### Pair registers

Pn names the pair F2n:F2n+1, the register a DFP Extended (Q-form) instruction names by its even FPR; the allocator’s handling is described under Register-pair allocation above. A copy is two FMR, and a spill or restore is two STFD or two LFD (decimal128Spill in ppc64/ssa.go), low word at +0.

The Pair ops connect whole values to their words:

| Op | Instructions | Purpose |
| --- | --- | --- |
| PairMake | two FMR | decimal128 from high and low FPR words |
| PairWord \[0/1\] | FMR, often none | high or low word as a float64 |
| PairMTVSRD, PairMFVSRD | MTVSRD, MFVSRD | words to and from GPRs |
| PairLoad | two LFD | load from adjacent words (formed from two FMOVDload by a rule) |
| PairStoreHi, PairStoreLo | STFD | store one word |
| PairZero | two XXLXOR | all-zero bits, rematerializable |
| PairXORHi, PairXORWord | XXLXOR | the memory-form mask on the high word |
| PairNEGHi | FNEG | negation: flip the sign in the high word |

### Moves between GPRs and FPRs

decimal64 values flow through SSA as uint64. Each DFP op is wrapped in MTVSRD on its inputs and MFVSRD on its result, and rules cancel an MFVSRD followed by an MTVSRD between two decimal operations. The memory-form XOR of a decimal64 is an Xor64 with 0x2238000000000000 in a GPR; for a decimal128 it is XXLXOR of the high word with the mask loaded by FMOVDconst.

## s390x target

The DFP lowering targets z13 and uses every DFP facility it needs without a fallback, including the floating-point extension facility (rounding-method fields, logical conversions) and the zoned-conversion instructions. s390x is big-endian, so a decimal128 in memory has its high word at +0, and its word order is the one the Principles of Operation fixes for a register pair (SA22-7832-14, p. 20-4).

| Item | Value | Where |
| --- | --- | --- |
| Integer argument registers | R2–R9 | S390XOps.go ParamIntRegNames |
| Float and decimal argument registers | F0–F15 | S390XOps.go ParamFloatRegNames |
| decimal64 in registers | one FPR | abi/abiutils.go |
| decimal128 in registers | FPR pair Fn:Fn+2, high word in Fn | abi/abiutils.go, S390XOps.go |
| decimal128 in memory | high word at +0, low word at +8 | s390x/dfp.go decimal128Spill |
| Pair registers | P0, P1, P4, P5, P8, P9, P12, P13 | S390XOps.go |

### Calling convention for decimals

A decimal128 argument takes the first pair, in the order P0, P1, P4, P5, P8, P9, P12, P13, whose two FPRs are both free (abi.ABIConfig.SetDecimalFPRHoles, allocateFloatHoles). Any other FPR part, a float or a decimal64, takes the lowest free FPR whose pair partner (Fn^2) is taken, else the lowest free FPR, so it does not break up a whole pair. With GOEXPERIMENT=decimal, float-only parameters therefore go to F0, F2, F1, F3, F4, F6, F5, F7 and so on, also in functions without decimals (DecimalFPRPartnerFirst). Without the experiment, a single-register part takes the lowest free FPR as upstream does, and only decimal128s inside the standard library keep their pairs.

> ⚠️ **ABI change on s390x.** With GOEXPERIMENT=decimal, linux/s390x ABIInternal changes for every Go function with floating-point parameters or results, not only those with decimals: floats go to F0, F2, F1, F3, F4, F6, … instead of F0, F1, F2, F3, …. Ordinary user-written assembly is ABI0 and reached through wrappers, so it is unaffected. The runtime’s own assembly declared \<ABIInternal> on s390x (memmove, memclrNoHeapPointers, the race hooks, internal/bytealg) takes only integer and pointer arguments, so the float order does not reach it; reflect follows the same rule as the compiler. Without the experiment, or with GOEXPERIMENT=decimal,decimalsoft, FPRs are assigned in order as upstream does.

### Pair registers

Pn is Fn:Fn+2, named as the Principles of Operation names a pair, by its lower-numbered register, which holds the high word. Because the halves are two apart, pairs interleave: P0 = F0:F2 and P1 = F1:F3 share no FPR but sit in each other’s range. The Pair ops match ppc64le’s (PairMake, PairWord, PairLoad, PairStoreHi, PairStoreLo, PairZero, PairNEGHi, PairXORHi, PairXORWord), with PairLGDR and PairLDGR for GPR moves. PairNEGHi is LCDFR on the high word.

### Moves and the memory-form mask

A decimal64 flows through SSA as uint64 and moves with LDGR and LGDR, which cancel between two decimal operations. The memory-form XOR is VX on the FPRs: an FPR is the left doubleword of the vector register of the same number, so VX on V(n) XORs Fn and leaves a right doubleword nobody reads. In a GPR, the high-word mask is XIHF, which XORs the leftmost 32 bits with an immediate.

### Rounding direction

Every DFP instruction that rounds is given its rounding method in its M3 or M4 field; Go leaves the FPC’s DFP rounding mode at ties to even and never relies on it for a constant direction. The eight methods 8–15 follow the same order as POWER’s DRN values 0–7 (ssa.S390XDRNRounding returns 8 + drn). A rounding direction known only at run time is set with SRNMT before the instruction and cleared to 0 after; those ops (ArithXTRVar, QAXTRVar, FIXTRVar, LDXTRVar and their decimal64 forms) are unsafe points, so asynchronous preemption cannot run other code with the direction set.

## Worked example: `*r = *p + *q`

One decimal128 addition through memory is 12 instructions in the assembler listing on each target, and 13 machine instructions, because the symbolic FMOVD that loads the zero mask from read-only data assembles to two (an address computation and the load). The listing has two loads per operand, one load of the zero mask, the XOR on each high word, one DFP add, the XOR back, two stores and the return. The listings come from `GOEXPERIMENT=decimal GOOS=linux go build -gcflags=-S` with the compiler at fb58f3bb87; comments are added.

```go
func Add128(r, p, q *decimal128) { *r = *p + *q }
```

**linux/ppc64le.** r, p, q arrive in R3, R4, R5. p goes to P0 = F0:F1 and q to P2 = F4:F5; the high word is in the even FPR and at memory offset +8.

```
FMOVD  (R4), F1                      // p low word (+0) to the odd FPR
FMOVD  8(R4), F0                     // p high word (+8) to the even FPR
FMOVD  $f64.2208000000000000(SB), F2 // zero mask: DPD encoding of 0E+0, high word
XXLXOR VS0, VS2, VS0                 // p to native DPD (high word only)
FMOVD  (R5), F5                      // q low word
FMOVD  8(R5), F4                     // q high word
XXLXOR VS4, VS2, VS4                 // q to native DPD
DADDQ  F4, F0, F0                    // P0 = p + q, rounded by FPSCR[DRN] = 0
FMOVD  F1, (R3)                      // low word of the sum; needs no mask
XXLXOR VS0, VS2, VS0                 // high word back to the memory form
FMOVD  F0, 8(R3)                     // high word of the sum
JMP    LR
```

**linux/s390x.** r, p, q arrive in R2, R3, R4. p goes to P0 = F0:F2 and q to P4 = F4:F6; the high word is in the lower-numbered FPR and at memory offset +0. The mask sits in F1, which no live pair is using.

```
FMOVD (R3), F0                       // p high word (+0)
FMOVD 8(R3), F2                      // p low word (+8)
FMOVD $f64.2208000000000000(SB), F1  // zero mask
VX    V1, V0, V0                     // p to native DPD: F0 is V0's left doubleword
FMOVD (R4), F4                       // q high word
FMOVD 8(R4), F6                      // q low word
VX    V1, V4, V4                     // q to native DPD
AXTRA $8, F4, F0, F0                 // P0 = p + q, rounding method 8 (ties to even)
VX    V1, V0, V1                     // high word back to the memory form, into F1
FMOVD F1, (R2)                       // high word of the sum
FMOVD F2, 8(R2)                      // low word of the sum
JMP   R14
```

The same function on decimal64 is 9 instructions in the listing (10 machine instructions) on each target: one load per operand, the mask load, the XOR on each, DADD or ADTRA, the XOR back, one store and the return. Between two decimal operations in registers, the XORs cancel and only the DFP instructions remain.

## Decimal floating point on ppc64le

The language operators, the conversions and most math/decimal methods compile to Power ISA DFP instructions with no call. The generic DPD ops carry POWER’s own encodings (DRN codes for directions, DCM bits for data classes), so the PPC64.rules lowering is mostly one-to-one.

| Go construct | decimal128 lowering | decimal64 lowering |
| --- | --- | --- |
| x + y, x − y, x \* y, x / y | DADDQ, DSUBQ, DMULQ, DDIVQ | DADD, DSUB, DMUL, DDIV |
| ==, <, <= (others by negation or swapped operands) | DCMPUQ, then a CR bit | DCMPU |
| decimal64 ↔ decimal128 | DCTQPQ widen; DRDPQ narrow, NaN narrowed in GPRs | — |
| int64 → decimal | DCFFIXQ | DCFFIX |
| uint64 → decimal | DCFFIXQ, plus 2^64 when negative as an int64 | via decimal128 |
| decimal → int64 | DRINTNQ toward zero, DCTFIXQ, NaN selected to 0 | DRINTN, DCTFIX |
| min, max | DCMPUQ with a branch and a NaN path (dpdMinMax128) | dpdMinMax64 |
| Trunc, Floor, Ceil, Round, RoundToEven; rd.ToIntegral | DRINTNQ with R and RMC | DRINTN |
| rd.Quantize | DQUAQ with RMC, or under DRN | DQUA |
| rd.QuoQuantize | DDIVQ in Round05Up, then DQUAQ; DTSTSFQ tests for 34 digits; see QuoQuantize below | DDIV in Round05Up, then DQUA; 16 digits tested with DIEX and DCMPU |
| float32, float64 ↔ decimal | runtime call | runtime call |
| rd.Add, Sub, Mul, Quo | DADDQ… between DRN set and clear | DADD… likewise |
| IsNormal, IsSubnormal, class tests | DTSTDCQ | — |
| SameQuantum | DTSTEXQ | — |
| Logb, exponent get and set | DXEXQ, DIEXQ, DRRNDQ | DXEX, DIEX |
| Compose, Decompose | DCFFIXQ, DCTFIXQ; 34 digits split with DSCRIQ and DSCLIQ | — |
| Abs, Neg, Copysign | FABS, FNEG, FCPSGN on the high word | same, on the word |
| Text formatting | DDEDPDQ gives 32 BCD digits | — |

### Rounding direction

The arithmetic instructions round only by FPSCR\[DRN\]. DRN is 0 (ties to even) except inside the compiler’s own rounding-direction sequences below, as FPSCR\[RN\] is 0 for float64: the kernel zeroes the FPSCR at exec, and only those sequences write DRN, restoring 0 immediately after the instruction. Quantize, Reround and Round To FP Integer have their own 2-bit RMC field, which encodes only some directions.

1. **Constant direction the instruction encodes.** DQUAQ takes TiesToEven, TowardZero and TiesToAway in RMC. DRINTNQ takes all but Round05Up through its R bit and primary or secondary RMC. No FPSCR write.
2. **Other constant direction.** MTFSFI sets DRN before the instruction, and a second MTFSFI clears it after (dfpSetDRN in ppc64/ssa.go). The ops are DQUAQDRN, DARITHQDRN, DRINTNQDRN, DRDPQDRN and DCFFIXDRN.
3. **Direction known at run time.** The DRN value is looked up in a table and set with MTFSF from an FPR (dfpSetVarDRN), then cleared with MTFSFI. The ops end in VarDRN.

Every DRN op is an unsafe point: asynchronous preemption between the set and the clear would run other code with the direction, and the runtime restores only the FPSCR’s low word. RoundTowardPositive.Add(x, y) is 8 instructions (the operator’s 6 plus two MTFSFI); with a variable direction it is 17.

### Where the hardware differs from the contract

The results must match internal/bid’s contract bit for bit once converted to BID; internal/bid’s TestOperators checks this on the target, a randomized differential test of every operator against the software kernel. The hardware already gives the contract’s value, quantum, overflow, underflow and signed zeros under ties to even, its NaN propagation (first signaling NaN, else first NaN, quieted with sign and payload) and unordered NaN comparisons. The compiler adds the rest:

- DCTFIX gives math.MinInt64 for a NaN; the contract gives 0, so a select on the NaN bits follows.
- DRDPQ keeps a NaN payload’s low digits when it does not fit decimal64; the contract makes it zero, so dpdNarrow narrows a NaN in GPRs.
- There is no unsigned convert-from-fixed before ISA 3.1, so uint64 conversions offset the operand by 2^63 or 2^64.
- Go’s min and max are not instructions; dpdMinMax64 and dpdMinMax128 branch on a compare.

### POWER8

All of the instructions above exist on POWER8. DTSTSF, DTSTSFQ, DSCLI(Q) and DSCRI(Q) were added to the assembler for this work and checked against GNU as. POWER9-only instructions (DTSTSFI, BCDCFSQ, BCDCTSQ, CNTTZD) and POWER10’s DCFFIXQQ and DCTFIXQQ are not used.

## Decimal floating point on s390x

s390x shares ppc64le’s generic DPD ops; S390X.rules translates POWER’s encodings into z/Architecture’s. Because every rounding instruction has a rounding-method field and the logical conversions exist, s390x needs fewer fix-up sequences than ppc64le.

| Go construct | decimal128 lowering | decimal64 lowering |
| --- | --- | --- |
| x + y, x − y, x \* y, x / y | AXTRA, SXTRA, MXTRA, DXTRA, M4 = 8 | ADTRA, SDTRA, MDTRA, DDTRA |
| ==, <, <= | CXTR, then LOCGR | CDTR, then LOCGR |
| decimal64 ↔ decimal128 | LXDTR widen; LDXTR narrow, result in the high register | — |
| int64 ↔ decimal | CXGTR, CGXTR | CDGTRA, CGDTR |
| uint64 ↔ decimal | CXLGTR, CLGXTR (one instruction each) | CDLGTR, CLGDTR |
| Trunc, Floor, Ceil, Round, RoundToEven; rd.ToIntegral | FIXTR with M3 | FIDTR |
| rd.Quantize | QAXTR with M4, two-NaN fix-up after | QADTR |
| rd.QuoQuantize | DXTRA with method 15 (Round05Up), then QAXTR; ESXTR tests for 34 digits; see QuoQuantize below | DDTRA, then QADTR; ESDTR tests for 16 digits |
| float32, float64 ↔ decimal | runtime call | runtime call |
| rd.Add, Sub, Mul, Quo | AXTRA… with M4 = 8 + DRN | ADTRA… likewise |
| Variable direction | SRNMT, the instruction with method 0, SRNMT 0 | same |
| Class tests | TDCXT (DCM translated by S390XDataClassMask) | — |
| Exponent and digit count | EEXTR, IEXTR, CEXTR, ESXTR | EEDTR, IEDTR, ESDTR |
| Coefficient shifts | SLXT, SRXT | — |
| Text formatting | CZXT: 32 ASCII digits in one instruction; CUXTR for up to 8 digits | — |
| Parsing | CXZT from ASCII digits, CXUTR from packed decimal | — |

### Notes on specific instructions

- **Conversions to and from uint64.** CONVERT TO LOGICAL and CONVERT FROM LOGICAL give the contract’s results for every operand with the invalid-operation mask off: 0 for a NaN or a value below 0 after truncation, the largest uint64 above the range and for +Inf (PoP Figure 20-19). ppc64le needs the 2^63 and 2^64 offset sequences instead (ir.DecimalDPDUnsigned).
- **Two-NaN Quantize.** z’s QUANTIZE, like POWER’s DQUA, propagates the second operand’s NaN unless only the third operand’s is signaling (PoP Figure 20-27). The fix-up after DQUAQ serves QAXTR too.
- **Formatting.** CZXT converts 32 digits, not 34, because converting all 34 was about 60 ns slower per call on the z17 (PoP p. 20-37, programming note 3). The two leading digits come from the declets in software. On the z17 this took 17–39% less time than CUXTR for values of nine digits or more.
- **Pair register constraints.** CUXTR and CXUTR take and give packed decimal in the fixed GPR pair R2:R3; CZXT and CXZT go through memory.

### Measured effect of the memory-form VX

Moving the zero-mask XOR from GPRs (LGDR, XIHF, LDGR) to VX in FPRs made `*r = *p + *q` 12 instructions for decimal128 (was 16) and 9 for decimal64 (was 11), counted in the assembler listing. On the z17 VM, decimal128 Add and Sub took 28–29% less time, and a decimal128 running sum took 59% less time with the loop-variable change (a 2.44× speedup); the geomean over 15 benchmarks was 16% less time.

## QuoQuantize in a single rounding

rd.QuoQuantize(x, y, q) must round the exact quotient x / y once, in direction rd, to the exponent of q. A divide followed by a quantize rounds twice and can give a different result. Both targets lower it to two DFP instructions with a software fallback for the cases where the hardware cannot guarantee one rounding (dpdQuoQuantize and dpdQuoQuantize64 in ssagen/dpd.go).

1. **Divide in Round05Up.** DDIVQ with FPSCR\[DRN\] = 0b111 on POWER, DXTRA with rounding method 15 on IBM Z. Round05Up (“round to prepare for shorter precision”) truncates and, if the result is inexact and its last digit is 0 or 5, increments that digit. An inexact quotient therefore never ends in 0 or 5.
2. **Quantize in rd.** DQUAQ, with rd in RMC where RMC encodes it and under DRN otherwise; QAXTR with rd’s method on IBM Z.

Why this rounds once: when the quantize drops at least one more digit, the dropped digits of an inexact quotient are neither all zero nor exactly half, and they lie below, at or above half exactly where the exact quotient’s digits do. The second rounding therefore decides as it would on the exact quotient.

### When it falls back to software

The instructions’ result is used unless one of these holds; then internal/decimal’s quoQuantize128 or quoQuantize64 computes it:

- **The quotient already has q’s exponent and may be inexact.** The quantize drops no digit, so Round05Up’s adjusted last digit would stand. That happens when the quotient has full precision (34 digits for decimal128, 16 for decimal64) or sits at the least exponent, where underflow may have dropped digits.
- **The result is a NaN.** The kernel chooses the NaN’s payload by its own rules. This also covers an inexact quotient whose exponent is above q’s: it has full precision, so quantizing it is invalid.

An exact quotient above q’s exponent is quantized exactly and needs no fallback when the rescaled coefficient fits the format’s precision. When it does not fit, the quantize is invalid and gives a NaN, which takes the fallback by the second rule.

### Testing for full precision

| Target | decimal128 | decimal64 |
| --- | --- | --- |
| POWER | DTSTSFQ against 34 (DFP Test Significance) | no digit-count instruction: DIEX moves the coefficient to exponent 0, FABS clears the sign, DCMPU compares it with 10^15 |
| IBM Z | ESXTR = 34 (EXTRACT SIGNIFICANCE) | ESDTR = 16 |

## Assembler and encodings

Both assemblers now cover the DFP instructions the compiler emits, and every encoding in the end-to-end test files was checked against GNU as (2.40 for ppc64, 2.42 for s390x).

| Date | Commit | Target | Instructions | Author |
| --- | --- | --- | --- | --- |
| 2026-12-23 | fb58f3bb87 | ppc64 | DTSTSF, DTSTSFQ | MiguelDecimal128 |
| 2026-12-23 | 5b1e7fbe6c | ppc64 | DSCLI, DSCLIQ, DSCRI, DSCRIQ | MiguelDecimal128 |
| 2026-12-22 | 18a1133f60 | s390x | XIHF; the D2(B2) form of SRNMT (direction from a register in one instruction) | MiguelDecimal128 |
| 2026-12-22 | 7b2f6e5158 | s390x | all long and extended DFP instructions of PoP chapter 20, plus LXR | MiguelDecimal128 |
| 2026-12-06 | 36d4349975 | ppc64 | MTFSF and MTFSFI with their L and W fields | MiguelDecimal128 |
| 2026-12-05 | 875ae8fb03 | ppc64 | DTSTDC, DTSTDCQ, DTSTEX, DTSTEXQ | MiguelDecimal128 |
| 2026-11-06 | d46bb48035 | ppc64 | fix: DMUL and DMULQ were encoded as FMUL opsets (A form); now X form like DADD | Marcelo Cantos |
| 2026-11-06 | fa16fc7a9c | ppc64 | conversions, exponent and BCD instructions, DQUA, DQUAI, DRRND, DRINTX, DRINTN and their Q forms | Marcelo Cantos |
| 2024-10-29 | 7403a6a122 | ppc64 | DADDQ, DSUBQ, DMULQ, DDIVQ; DCMPU, DCMPO and Q forms (upstream Go) | Jayanth Krishnamurthy |
| 2024-09-11 | b03b1acfb0 | ppc64 | DADD, DSUB, DMUL, DDIV (upstream Go) | Jayanth Krishnamurthy |

### Operand order

Both assemblers follow their target’s Go conventions, not the manuals’ order:

- **ppc64.** Z23-form instructions are written in the ISA’s operand order with the destination last, as XXPERMDI is: `DQUA FRA, FRB, $RMC, FRT` and `DRINTN $R, FRB, $RMC, FRT`. Q forms take even/odd FPR pairs and are named by the even register.
- **s390x.** Immediates come first, then the registers in the reverse of IBM’s order, the destination last. A four-operand instruction may now have a non-register second operand, as the zoned and packed conversions do (`$M3, $length, memory, register`).

### Operand checks

The s390x assembler rejects an extended operand outside an FPR pair (F0, F1, F4, F5, F8, F9, F12, F13), an odd register where an even/odd GPR pair is required, and out-of-range masks, lengths and displacements. ppc64error.s checks the range diagnostics for the ppc64 DFP fields.

## Testing and validation

Correctness is defined by internal/bid’s contract: on DFP targets, every result must equal the software result bit for bit once converted to BID. The tests below enforce that on real hardware and check the generated code.

| Test | Where | What it checks |
| --- | --- | --- |
| TestOperators, native\_dpd\_test.go, dpd\_\*\_test.go | src/internal/bid | randomized differential test: every operator against the software kernel, 10^5 cases each (10^4 with -short, 10^6 with -bid.long), on the target |
| TestDecimalRoundingMode | src/internal/bid | FPSCR\[DRN\] is 0 at run time on ppc64le |
| operators\_, methods\_, mathdecimal\_vectors\_test.go | src/internal/bid | the published decimal test vectors through the operators, RoundingDirection methods, math/decimal and strconv |
| test/codegen/decimal.go | test/codegen | 76 ppc64le and 76 s390x checks: most require the DFP instruction and no call; three per target require the runtime call (conversions between decimal and binary floating point) |
| regalloc\_pair\_test.go | src/cmd/compile/internal/ssacompile | pair allocation and edge shuffles on the ppc64le and s390x configurations |
| -d=ssa/check/on | compiler flag | register state between instructions and after each edge shuffle |
| testdata/ppc64.s, s390x.s, ppc64error.s | src/cmd/asm/internal/asm | encodings, matched byte for byte with GNU as |
| runtime-gdb\_test.go | src/runtime | DWARF pieces of a decimal128 in an FPR pair (skipped before gdb 17 on s390x) |

### Machines

| Machine | Hardware | Used for |
| --- | --- | --- |
| POWER box | POWER9 KVM guest, hardware DFP, 4 vCPU, 7 GB | ppc64le validation; GOPPC64=power8 and power9 builds |
| s390x VM | z17 LinuxONE guest, big-endian | s390x validation and timings |
| GitHub Actions (approved 2026-12-22) | ubuntu-26.04-s390x, ubuntu-26.04-ppc64le-p10 | CI probe on branch ci-ibm-runners; no POWER9 runner |

A non-performance change gets a validation run: install, the test steps, and at most one benchmark pass. Performance changes are judged by alternated A/B rounds against the current upstream head, built with -ldflags=-funcalign=64 so code placement does not decide small differences. GOEXPERIMENT=decimal,decimalsoft gives the software result on the same machine for comparison.

## References

### Architecture manuals

| Document | Version | Used for | Link |
| --- | --- | --- | --- |
| Power ISA | Version 3.1C, 2024-05-26 | DFP instructions (Book I, ch. 5), rounding control (§5.5.2), NaN rules (§5.5.1), FPSCR, MTFSF and MTFSFI (§4.6.10) | [OpenPOWER download](https://files.openpowerfoundation.org/s/AKX2KtLkwCXxEaC) |
| Power ISA | Version 2.07B, 2017-03-28 | the POWER8 baseline; DTSTSF and DSCLI encodings (pp. 191, 209) | [IBM download](https://ibm.ent.box.com/s/jd5w15gz301s5b5dt375mshpq9c3lh4u) |
| Power ISA, all versions | — | version list and downloads | [OpenPOWER ISA page](https://openpowerfoundation.org/specifications/isa/) |
| z/Architecture Principles of Operation | SA22-7832-14 | DFP instructions (ch. 20), register pairs (p. 9-9, p. 20-4), QUANTIZE (Fig. 20-27), CONVERT TO LOGICAL (Fig. 20-19), CONVERT TO ZONED (p. 20-36), FPC rounding modes (Fig. 9-7) | [IBM PDF](https://www.ibm.com/docs/en/module_1678991624569/pdf/SA22-7832-14.pdf) |
| 64-Bit ELF V2 ABI Specification | 2.1.5, 2020-12-01 | quad-precision decimal in an even/odd FPR pair | [OpenPOWER download](https://files.openpowerfoundation.org/s/BQQamwXzkTAZQ2R), [ABI page](https://openpowerfoundation.org/specifications/64bitelfabi/) |

As of 2026-12-26 the PoP and Power ISA pages answered; the file behind each OpenPOWER download link was not opened.

### Source files

| Area | Files (under src/cmd/compile/internal unless noted) |
| --- | --- |
| ssagen emitters | ssagen/dpd.go, ssagen/intrinsics.go |
| Passes | ssacompile/decimalexpand\*.go, decimalphi.go, softdecimal.go, expand\_calls.go, regalloc.go |
| Ops and rules | ssa/\_gen/PPC64Ops.go, PPC64.rules, PPC64latelower.rules, S390XOps.go, S390X.rules, S390Xlatelower.rules |
| Code generation | ppc64/ssa.go, s390x/ssa.go, s390x/dfp.go |
| ABI | abi/abiutils.go, types/size.go, ir/decimal.go |
| Assemblers | src/cmd/internal/obj/ppc64, src/cmd/internal/obj/s390x, src/cmd/asm/internal/asm/testdata |
| Encodings | src/internal/bid/dpd.go (DPD, memory-form masks) |
| Design notes | research/ppc64le-dfp/README.md, research/decimal128-whole-ssa/ |

### Issues and pull requests

- [golang/go#19787](https://github.com/golang/go/issues/19787): the decimal floating-point proposal this work serves.
- [marcelocantos/go-decimal-proposal#60](https://github.com/marcelocantos/go-decimal-proposal/issues/60): ppc64le DFP tracking issue.
- [marcelocantos/go-decimal-proposal#61](https://github.com/marcelocantos/go-decimal-proposal/issues/61): RoundingDirection methods.
- [marcelocantos/go-decimal-proposal#66](https://github.com/marcelocantos/go-decimal-proposal/issues/66): s390x DFP.
- [marcelocantos/go#11](https://github.com/marcelocantos/go/pull/11): ppc64le and s390x lowering (draft); [marcelocantos/go#12](https://github.com/marcelocantos/go/pull/12): RoundingDirection methods (draft, stacked on #11).
