// Package id generates short random identifiers for runs and traces.
package id

import (
	"crypto/rand"
	"encoding/hex"
)

// New returns a 16-character random hex string.
func New() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "0000000000000000"
	}
	return hex.EncodeToString(b[:])
}
