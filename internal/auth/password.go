package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	memoryKiB  = 19 * 1024
	iterations = 2
	threads    = 1
	saltBytes  = 16
	keyBytes   = 32

	concurrentHashes = 4
)

var (
	hashing    = make(chan struct{}, concurrentHashes)
	hashPrefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, memoryKiB, iterations, threads)
	absentUser = HashPassword(rand.Text())
)

func HashPassword(password string) string {
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	return hashPrefix + base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(derive(password, salt))
}

func VerifyPassword(hash, password string) (bool, error) {
	rest, ok := strings.CutPrefix(hash, hashPrefix)
	if !ok {
		return false, errors.New("password hash has an unknown format")
	}
	rawSalt, rawKey, _ := strings.Cut(rest, "$")
	salt, saltErr := base64.RawStdEncoding.DecodeString(rawSalt)
	key, keyErr := base64.RawStdEncoding.DecodeString(rawKey)
	if err := errors.Join(saltErr, keyErr); err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(key, derive(password, salt)) == 1, nil
}

func SpendTimeAsIfVerifying(password string) {
	VerifyPassword(absentUser, password)
}

func derive(password string, salt []byte) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, iterations, memoryKiB, threads, keyBytes)
}
