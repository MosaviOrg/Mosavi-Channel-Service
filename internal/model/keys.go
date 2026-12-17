package model

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
)

// secp256k1Order is the order n of the secp256k1 group: a private key k is valid when 0 < k < n.
var secp256k1Order, _ = new(big.Int).SetString("fffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141", 16)

// checkPrivateKey reports whether s is a usable secp256k1 private key: 64 hex characters with 0 < k < n.
// The returned errors never contain the key: the error texts of the crypto libraries quote the key, so a bad key is
// caught here, at start-up, instead of surfacing later in a log line.
func checkPrivateKey(s string) error {
	if len(s) != 64 { // surrounding spaces are rejected too: the key is used exactly as configured
		return errors.New("must be 64 hex characters")
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return errors.New("must be 64 hex characters")
	}
	k := new(big.Int).SetBytes(b)
	if k.Sign() == 0 || k.Cmp(secp256k1Order) >= 0 {
		return errors.New("is not a valid secp256k1 private key (0 < k < n)")
	}
	return nil
}

// ValidateKeys checks the configured private keys at start-up; an empty key means the feature is off and is not checked.
// MosaviServiceNsec encrypts HTTP responses and channel-chat pushes: with an unusable key every encryption would fail, and
// a response or push whose encryption fails is not sent in plaintext.
func (b Basic) ValidateKeys() error {
	for _, k := range []struct{ name, value string }{
		{"basic.MosaviServiceNsec", b.MosaviServiceNsec},
		{"basic.MosaviEventNsec", b.MosaviEventNsec},
	} {
		if strings.TrimSpace(k.value) == "" {
			continue
		}
		if err := checkPrivateKey(k.value); err != nil {
			return errors.New(k.name + " " + err.Error())
		}
	}
	return nil
}
