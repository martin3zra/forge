package foundation

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sync/atomic"

	"golang.org/x/crypto/bcrypt"
)

// DefaultHashCost is the bcrypt cost Make uses unless SetHashCost changes it.
const DefaultHashCost = 14

var hashCost atomic.Int32

// SetHashCost sets the bcrypt cost Make uses from now on, for every Hash.
// Test suites lower it to bcrypt.MinCost in TestMain so that creating users
// stays fast; production code leaves the default. Check reads the cost from
// the stored hash, so hashes made at any cost still verify. It panics on a
// cost outside bcrypt's range.
func SetHashCost(cost int) {
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		panic(fmt.Sprintf("foundation: bcrypt cost %d outside %d..%d", cost, bcrypt.MinCost, bcrypt.MaxCost))
	}
	hashCost.Store(int32(cost))
}

// HashCost reports the bcrypt cost Make uses.
func HashCost() int {
	if c := hashCost.Load(); c != 0 {
		return int(c)
	}
	return DefaultHashCost
}

type Hash struct{}

func NewHashable() Hash {
	return Hash{}
}
func (Hash) Make(value string) string {
	bytes, err := bcrypt.GenerateFromPassword([]byte(value), HashCost())
	if err != nil {
		panic(err.Error())
	}

	return string(bytes)
}

func (Hash) Check(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

func (Hash) Sha1HMAC(input, secret string) string {
	h := hmac.New(sha1.New, []byte(secret))
	h.Write([]byte(input))
	return hex.EncodeToString(h.Sum(nil))
}

func (Hash) Sha1(input string) string {
	h := sha1.New()
	h.Write([]byte(input))
	return hex.EncodeToString(h.Sum(nil))
}

func (h Hash) HMACEquals(raw, signature, secret string) bool {
	expected := h.Sha1HMAC(raw, secret)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func (h Hash) Sha1Equals(raw, expectedHash string) bool {
	computedHash := h.Sha1(raw)
	return computedHash == expectedHash
}
