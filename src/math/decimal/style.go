// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build goexperiment.decimal

package decimal

import impl "internal/decimal"

// The styles are numbered as internal/bid's StyleAutomatic and the others.

// A Style is a text form of a decimal value from the General Decimal
// Arithmetic specification, for [Text] and [Append]. Go's own text form,
// which println, fmt's %v and [strconv.FormatDecimal] write, follows a
// float64's; the styles follow the specification, in which the published
// conformance suites are written. Every style writes an infinity as
// "Infinity" or "-Infinity" and a NaN as "NaN", with its sign, "sNaN" when
// it is signaling, and its payload ("-sNaN42").
type Style int

const (
	// StyleAutomatic is the to-scientific-string form: plain notation
	// when the exponent is at most 0 and the exponent of the leading
	// digit at least -6, exponential notation otherwise: "1.50",
	// "0.0000012", "1.2E-7", "1E+3".
	StyleAutomatic Style = iota
	// StyleExponential is always exponential notation, one digit before
	// the point: "1.50E+0", "1E+3".
	StyleExponential
	// StyleEngineering is the to-engineering-string form: plain notation
	// where StyleAutomatic has it, and otherwise an exponent that is a
	// multiple of three, with one to three digits before the point:
	// "12.3E+3", "10E+3" for 1E+4, "0.00E+6" for 0E+4. Where it pads the
	// coefficient with zeros, as for 1E+4, the printed form does not show
	// the quantum.
	StyleEngineering
	// StyleCoefficientExponent is the coefficient's digits and the
	// exponent, with no point: "150E-2" for 1.50, "0E+0".
	StyleCoefficientExponent
)

// String returns the name of the style: "Automatic", "Exponential",
// "Engineering" or "CoefficientExponent".
func (s Style) String() string {
	switch s {
	case StyleAutomatic:
		return "Automatic"
	case StyleExponential:
		return "Exponential"
	case StyleEngineering:
		return "Engineering"
	case StyleCoefficientExponent:
		return "CoefficientExponent"
	}
	return "Style(?)"
}

// Text returns x in the given style. For a finite x, [strconv.ParseDecimal]
// of the text returns x's value, and in every style but StyleEngineering
// also its quantum. Where StyleEngineering pads the coefficient with zeros
// to reach a multiple of three, the printed form does not show the quantum:
// 1E+4 prints as "10E+3", which parses to exponent 3.
func Text[D Decimal](x D, style Style) string { return impl.Text[D](x, int(style)) }

// Append appends x in the given style to b and returns the extended
// buffer, as Text writes it.
func Append[D Decimal](b []byte, x D, style Style) []byte {
	return impl.Append[D](b, x, int(style))
}
