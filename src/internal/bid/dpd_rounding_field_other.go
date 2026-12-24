// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !s390x

package bid

// DPDRoundingField reports whether the DFP instructions of a DPD target
// take any rounding direction in a field of their own: on s390x only.
// See dpd_rounding_field_s390x.go.
const DPDRoundingField = false
