// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package decimal

import "internal/bid"

// ParseDir reads s, in strconv.ParseDecimal's grammar without its
// hexadecimal numerals, as a value of the format of bitSize (64, or 128
// for any other), rounded once in direction rd: math/decimal's
// RoundingDirection.ParseDecimal. The kernel reads the numeral, its
// underscores and the special words; as in strconv's kernelParse, a
// signaling NaN or a NaN with a payload is a syntax error and a NaN loses
// its sign. syntax reports a malformed s, and the result is then zero.
// overflow reports a value beyond the format's range, and the result is
// then the infinity or the largest finite value that rd selects.
func ParseDir(s string, bitSize int, rd RoundingDirection) (d decimal128, syntax, overflow bool) {
	var (
		x  bid.UBD128
		st bid.Status
	)
	if bitSize == 64 {
		b, st64 := bid.Parse64(s, rd.direction())
		if bid.IsNaN64(b) && st64&bid.Syntax == 0 {
			if bid.IsSignaling64(b) || nanPayloadText(s) {
				return 0, true, false
			}
			b = bid.NaN64
		}
		x, st = bid.UBDWiden128(b), st64
	} else {
		x, st = bid.UBDParse128(s, rd.direction())
		if x.Hi>>59 == bid.UBDNaNTag && st&bid.Syntax == 0 {
			if x.Hi>>58 == bid.UBDSNaNTag || nanPayloadText(s) {
				return 0, true, false
			}
			x = bid.UBD128{Hi: bid.UBDNaNHi}
		}
	}
	if st&bid.Syntax != 0 {
		return 0, true, false
	}
	return fromUBD(x), false, st&bid.Overflow != 0
}

// nanPayloadText reports whether s, which the kernel read as a NaN, ends in
// a digit: it has a payload ("nan42", "nan0").
func nanPayloadText(s string) bool {
	c := s[len(s)-1]
	return '0' <= c && c <= '9'
}
