// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package decimal

import "internal/bid"

// Text and Append are math/decimal's Text and Append: the text styles of
// the General Decimal Arithmetic specification (bid.StyleAutomatic and the
// others), from the native encoding's digits. A decimal64 is widened to
// decimal128, which keeps its value, quantum and payload.

func Text[D Decimal](x D, style int) string {
	var buf [bid.MaxLen128 + 8]byte
	return string(Append(buf[:0], x, style))
}

func Append[D Decimal](dst []byte, x D, style int) []byte {
	return appendText128(dst, decimal128(x), style)
}

func appendText128(dst []byte, d decimal128, style int) []byte {
	if bid.NativeDPD {
		return bid.DPDAppendText128(dst, dpdWords(d), style)
	}
	return bid.UBDAppendText128(dst, ubdWords(d), style)
}
