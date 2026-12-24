// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !s390x

package bid

// dpdUnsignedConvert reports whether the DFP unit converts to and from an
// unsigned 64-bit integer: on s390x only. See
// dpd_unsigned_convert_s390x.go.
const dpdUnsignedConvert = false
