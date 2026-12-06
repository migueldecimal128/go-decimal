// run
//go:build goexperiment.decimal

// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// On linux/ppc64le, F30 and F31 hold the masks that convert decimals
// between their memory form and DPD, and ABI0 assembly may change them.
// The POWER assembly for SHA-256 and SHA-512 writes VS30 and VS31, which
// are F30 and F31. Decimal arithmetic after each call must still be right,
// in the caller, in a deferred call, and after a recovered panic.
package main

import (
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
)

var data = []byte("decimal masks in F30 and F31")

//go:noinline
func hash() byte {
	a := sha256.Sum256(data)
	b := sha512.Sum512(data)
	return a[0] ^ b[0]
}

//go:noinline
func work128(x, y decimal128) (decimal128, byte) {
	h := hash()
	return x*y + x, h
}

//go:noinline
func work64(x, y decimal64) (decimal64, byte) {
	h := hash()
	return x*y + x, h
}

//go:noinline
func deferred() (r decimal128) {
	defer func() { r = r + decimal128(1) }()
	hash()
	return decimal128(41)
}

//go:noinline
func recovered() (r decimal64) {
	defer func() {
		recover()
		r = r + decimal64(2)
	}()
	r = decimal64(40)
	hash()
	var p *int
	_ = *p
	return 0
}

func check(what string, got, want any) {
	if got != want {
		panic(fmt.Sprintf("%s: got %v, want %v", what, got, want))
	}
}

func main() {
	for i := 0; i < 3; i++ {
		x, h := work128(decimal128(12.5), decimal128(4))
		check("decimal128", x, decimal128(62.5))
		y, h2 := work64(decimal64(12.5), decimal64(4))
		check("decimal64", y, decimal64(62.5))
		check("hash", h, h2)
		check("deferred", deferred(), decimal128(42))
		check("recovered", recovered(), decimal64(42))
	}
	// A conversion after the hash, in the same function.
	hash()
	s := fmt.Sprint(decimal128(1.25) + decimal128(1))
	check("Sprint", s, "2.25")
}
