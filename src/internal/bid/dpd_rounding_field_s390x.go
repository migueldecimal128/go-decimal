// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package bid

// DPDRoundingField reports whether, where decimals are stored as DPD
// (NativeDPD), every DFP instruction that rounds takes any rounding
// direction in a field of its own, as z/Architecture's do (the M3 or M4
// rounding method), so that DPDCompose128, DPDDecompose128,
// DPDScaleBDir128 and their decimal64 forms are DFP instructions
// (dpd_compose.go). It is cmd/compile/internal/ir.DecimalDPDRoundingField.
const DPDRoundingField = true
