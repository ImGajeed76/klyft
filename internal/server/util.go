package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

// newRunID returns an unguessable run identifier.
//
// 128 bits from crypto/rand, which is what lets the id itself be the capability
// to fetch a run's result. klyft therefore needs no session, no account, and no
// way for one visitor's runs to reach another.
func newRunID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// writeJSON encodes a response body, ignoring a write failure because a client
// that has gone away leaves nowhere to report one.
func writeJSON(w http.ResponseWriter, body any) {
	//nolint:errcheck,gosec // the client has gone; there is nowhere to report this
	json.NewEncoder(w).Encode(body)
}
