// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid

// dpdUnsignedConvert reports whether the DFP unit converts to and from an
// unsigned 64-bit integer, as z/Architecture's CONVERT TO LOGICAL and
// CONVERT FROM LOGICAL do; POWER's DFP Convert To Fixed and Convert From
// Fixed take a signed one. DPDDecompose128 splits a coefficient by it.
// It is cmd/compile/internal/ir.DecimalDPDUnsigned.
const dpdUnsignedConvert = true
