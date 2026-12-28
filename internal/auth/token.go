package auth

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	AccessTokenLifetime  = 15 * time.Minute
	RefreshTokenLifetime = 30 * 24 * time.Hour

	issuer          = "music-central"
	minSecretLength = 32
	publishedSecret = "local-development-only-not-for-deployment"
)

type Signer struct {
	secret []byte
}

func IsPublished(secret string) bool { return secret == publishedSecret }

func NewSigner(secret string) (*Signer, error) {
	if len(secret) < minSecretLength {
		return nil, errors.New("JWT_SECRET must have at least 32 characters")
	}
	return &Signer{secret: []byte(secret)}, nil
}

func (s *Signer) DeriveKey(purpose string) ([]byte, error) {
	return hkdf.Key(sha256.New, s.secret, nil, issuer+" "+purpose, sha256.Size)
}

type claims struct {
	jwt.RegisteredClaims
	SessionID string `json:"sid,omitempty"`
}

func (s *Signer) Sign(userID, sessionID uuid.UUID, now time.Time) (string, time.Time, error) {
	expires := now.Add(AccessTokenLifetime)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
		SessionID: sessionID.String(),
	}).SignedString(s.secret)
	return token, expires, err
}

func (s *Signer) Verify(token string) (userID, sessionID uuid.UUID, err error) {
	var found claims
	_, err = jwt.ParseWithClaims(token, &found, func(*jwt.Token) (any, error) { return s.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithIssuer(issuer), jwt.WithExpirationRequired())
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if found.SessionID != "" {
		if sessionID, err = uuid.Parse(found.SessionID); err != nil {
			return uuid.Nil, uuid.Nil, err
		}
	}
	userID, err = uuid.Parse(found.Subject)
	return userID, sessionID, err
}

func NewRefreshToken() string { return rand.Text() + rand.Text() }

func HashRefreshToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
