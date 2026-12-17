package service

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
)

// Character set [0-9a-zA-Z], used to generate the seed and the random part of link_code.
const seedAlphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

const (
	// seed length (crypto random, length 64)
	seedLength = 64
	// Length of the random part of link_code (the part after the ch_ prefix; total length = len(channelLinkCodePrefix) + linkCodeRandomLength = 15,
	// which satisfies both the DB CHECK length >= 10 and the docs pattern '^(ch_[A-Za-z0-9_-]+)?$')
	linkCodeRandomLength = 12
	// channelLinkCodePrefix is the fixed prefix of channel linkCode (decision, option 2:
	// the gateway dispatches to channel-service / group-service by the 2-character prefix + underscore, with no DB lookup needed).
	channelLinkCodePrefix = "ch_"
)

// SeedGenerator is the interface for generating channel seed / channelId / link_code.
//
// Extracted as an interface so tests can inject scenarios such as "persistent conflicts" (G4 impl<->test contract).
type SeedGenerator interface {
	// NewSeed generates a crypto-random seed (character set [0-9a-zA-Z], length 64).
	NewSeed() (string, error)
	// DeriveChannelID = lowercase_hex(sha256(callerPubkey concatenated directly with seed, no separator)).
	DeriveChannelID(callerPubkey, seed string) string
	// NewLinkCode generates a link_code (form "ch_" + 12 random [0-9a-zA-Z] characters, total length 15).
	NewLinkCode() (string, error)
}

// cryptoSeedGenerator is the default implementation based on crypto/rand.
type cryptoSeedGenerator struct{}

// NewSeedGenerator is the constructor of the default implementation (provided by fx).
func NewSeedGenerator() SeedGenerator { return &cryptoSeedGenerator{} }

func randomString(n int) (string, error) {
	buf := make([]byte, n)
	max := big.NewInt(int64(len(seedAlphabet)))
	for i := 0; i < n; i++ {
		idx, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		buf[i] = seedAlphabet[idx.Int64()]
	}
	return string(buf), nil
}

func (g *cryptoSeedGenerator) NewSeed() (string, error) {
	return randomString(seedLength)
}

func (g *cryptoSeedGenerator) DeriveChannelID(callerPubkey, seed string) string {
	sum := sha256.Sum256([]byte(callerPubkey + seed))
	return hex.EncodeToString(sum[:])
}

func (g *cryptoSeedGenerator) NewLinkCode() (string, error) {
	suffix, err := randomString(linkCodeRandomLength)
	if err != nil {
		return "", err
	}
	return channelLinkCodePrefix + suffix, nil
}
