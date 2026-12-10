// Package password stores passwords as Argon2id hashes, in the PHC string
// form other tools read too: "$argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>".
// Nothing that can be turned back into the password is kept.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// The cost of a hash, as RFC 9106 recommends where memory allows: 64 MiB
// and three passes take a moment to check, which is nothing for one sign-in
// and a great deal for someone trying billions of guesses. A hash keeps the
// cost it was made with, so these can change without breaking older ones.
const (
	memoryKiB = 64 * 1024
	passes    = 3
	threads   = 4
	saltLen   = 16
	keyLen    = 32
)

var b64 = base64.RawStdEncoding

// MinLength is the fewest characters a new password may have.
const MinLength = 8

// Hash makes a hash of a password to store.
func Hash(pw string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, passes, memoryKiB, threads, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memoryKiB, passes, threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Check reports whether a password is the one a hash was made of. A hash it
// cannot read matches nothing.
func Check(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil || time == 0 || threads == 0 {
		return false
	}
	salt, err1 := b64.DecodeString(parts[4])
	key, err2 := b64.DecodeString(parts[5])
	if err := errors.Join(err1, err2); err != nil || len(key) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, time, memory, threads, uint32(len(key)))
	return subtle.ConstantTimeCompare(got, key) == 1
}
