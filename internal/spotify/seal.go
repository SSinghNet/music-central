package spotify

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	stateLifetime = 10 * time.Minute
	expiryLength  = 8
	nonceLength   = 16
)

type sealer struct {
	tokens   cipher.AEAD
	stateKey []byte
}

func newSealer(deriveKey func(purpose string) ([]byte, error)) (*sealer, error) {
	tokenKey, err := deriveKey("spotify tokens")
	if err != nil {
		return nil, err
	}
	stateKey, err := deriveKey("spotify link state")
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(tokenKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &sealer{tokens: aead, stateKey: stateKey}, err
}

func (s *sealer) seal(userID uuid.UUID, token string) []byte {
	return s.tokens.Seal(nil, nil, []byte(token), userID[:])
}

func (s *sealer) open(userID uuid.UUID, sealed []byte) (string, error) {
	token, err := s.tokens.Open(nil, nil, sealed, userID[:])
	if err != nil {
		return "", errors.New("the stored Spotify token cannot be read")
	}
	return string(token), nil
}

func (s *sealer) state(userID uuid.UUID, now time.Time) string {
	body := binary.BigEndian.AppendUint64(nil, uint64(now.Add(stateLifetime).Unix()))
	nonce := make([]byte, nonceLength)
	rand.Read(nonce)
	body = append(body, nonce...)
	return base64.RawURLEncoding.EncodeToString(append(body, s.sign(userID, body)...))
}

func (s *sealer) stateIsValid(userID uuid.UUID, state string, now time.Time) bool {
	raw, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil || len(raw) != expiryLength+nonceLength+sha256.Size {
		return false
	}
	body, signature := raw[:expiryLength+nonceLength], raw[expiryLength+nonceLength:]
	return hmac.Equal(signature, s.sign(userID, body)) && now.Unix() < int64(binary.BigEndian.Uint64(body))
}

func (s *sealer) sign(userID uuid.UUID, body []byte) []byte {
	mac := hmac.New(sha256.New, s.stateKey)
	mac.Write(userID[:])
	mac.Write(body)
	return mac.Sum(nil)
}
