package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"

	"github.com/SSinghNet/music-central/internal/api"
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
	hashing    = api.NewSlots(concurrentHashes)
	hashPrefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, memoryKiB, iterations, threads)
	absentUser = encode(newSalt(), make([]byte, keyBytes))
)

func HashPassword(ctx context.Context, password string) (string, error) {
	salt := newSalt()
	key, err := derive(ctx, password, salt)
	if err != nil {
		return "", err
	}
	return encode(salt, key), nil
}

func VerifyPassword(ctx context.Context, hash, password string) (bool, error) {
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
	found, err := derive(ctx, password, salt)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(key, found) == 1, nil
}

func SpendTimeAsIfVerifying(ctx context.Context, password string) error {
	_, err := VerifyPassword(ctx, absentUser, password)
	return err
}

func newSalt() []byte {
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	return salt
}

func encode(salt, key []byte) string {
	return hashPrefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key)
}

func derive(ctx context.Context, password string, salt []byte) ([]byte, error) {
	release, err := hashing.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return argon2.IDKey([]byte(password), salt, iterations, memoryKiB, threads, keyBytes), nil
}
