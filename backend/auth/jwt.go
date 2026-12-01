package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Claims represents the JWT claims for authenticated users
type Claims struct {
	SteamID  string `json:"steam_id"`
	UserID   uint64 `json:"uid"`
	Username string `json:"name"`
	jwt.RegisteredClaims
}

// ErrBanned is returned when a token is requested for, or presented by, a
// banned Steam ID.
var ErrBanned = errors.New("steam ID is banned")

// JWTService handles JWT token generation and validation
type JWTService struct {
	secret         []byte
	expirationDays int
	// isBanned reports whether a Steam ID must be refused. It is consulted on
	// every token validation, so a ban also invalidates tokens issued before it.
	isBanned func(steamID string) bool
}

// NewJWTService creates a new JWT service. isBanned may be nil.
func NewJWTService(secret string, expirationDays int, isBanned func(steamID string) bool) *JWTService {
	if isBanned == nil {
		isBanned = func(string) bool { return false }
	}
	return &JWTService{
		secret:         []byte(secret),
		expirationDays: expirationDays,
		isBanned:       isBanned,
	}
}

// GenerateToken creates a new JWT token for a user
func (j *JWTService) GenerateToken(steamID string, userID uint64, username string) (string, error) {
	if j.isBanned(steamID) {
		return "", ErrBanned
	}

	now := time.Now()
	expiresAt := now.AddDate(0, 0, j.expirationDays)

	claims := Claims{
		SteamID:  steamID,
		UserID:   userID,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   steamID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			NotBefore: jwt.NewNumericDate(now),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(j.secret)
	if err != nil {
		return "", fmt.Errorf("failed to sign token: %w", err)
	}

	return tokenString, nil
}

// ValidateToken validates a JWT token and returns the claims
func (j *JWTService) ValidateToken(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		// Validate the signing method
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return j.secret, nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to parse token: %w", err)
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}

	if j.isBanned(claims.SteamID) || j.isBanned(claims.Subject) {
		return nil, ErrBanned
	}

	return claims, nil
}
