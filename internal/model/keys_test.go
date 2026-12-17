package model

import (
	"strings"
	"testing"
)

// testPrivateKey is a freshly generated secp256k1 private key used only by these tests.
const testPrivateKey = "9b0cf379ecc36f41ba00efe91f52f0a4eb411e855125a828a91e234f59e5e3b9"

// A configured private key that cannot be used stops start-up, and the error never quotes the key.
func TestValidateKeysRejectsUnusableKeys(t *testing.T) {
	bad := map[string]string{
		"too short":   "abcd",
		"not hex":     strings.Repeat("zz", 32),
		"zero":        strings.Repeat("0", 64),
		"order n":     "fffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141",
		"above n":     strings.Repeat("f", 64),
		"with spaces": " " + testPrivateKey + " ",
	}
	for name, key := range bad {
		for _, field := range []string{"basic.MosaviServiceNsec", "basic.MosaviEventNsec"} {
			b := Basic{}
			if field == "basic.MosaviServiceNsec" {
				b.MosaviServiceNsec = key
			} else {
				b.MosaviEventNsec = key
			}
			err := b.ValidateKeys()
			if err == nil || !strings.Contains(err.Error(), field) {
				t.Fatalf("%s in %s: want an error naming the field, got %v", name, field, err)
			}
			if trimmed := strings.TrimSpace(key); len(trimmed) >= 8 && strings.Contains(err.Error(), trimmed[:8]) {
				t.Fatalf("%s in %s: the error must not quote the key: %v", name, field, err)
			}
		}
	}
}

func TestValidateKeysAcceptsUsableOrEmptyKeys(t *testing.T) {
	for _, key := range []string{"", testPrivateKey, strings.ToUpper(testPrivateKey)} {
		if err := (Basic{MosaviServiceNsec: key, MosaviEventNsec: key}).ValidateKeys(); err != nil {
			t.Fatalf("key %q: unexpected error %v", key, err)
		}
	}
}
