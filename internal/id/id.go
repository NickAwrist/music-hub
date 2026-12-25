// Package id generates prefixed random identifiers.
package id

import (
	"crypto/rand"
	"encoding/base32"
	"strings"
)

var encoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// New returns a random ID prefixed with kind, such as "song_k3v9x2m4q8ta".
func New(kind string) string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw) // crypto/rand.Read never returns an error.
	return kind + "_" + strings.ToLower(encoding.EncodeToString(raw)[:12])
}
