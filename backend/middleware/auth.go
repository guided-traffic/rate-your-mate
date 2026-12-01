package middleware

import (
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/guided-traffic/rate-your-mate/backend/auth"
)

const (
	// ContextKeyClaims is the key used to store JWT claims in the Gin context
	ContextKeyClaims = "claims"
)

// AccountChecker tells whether the account a valid token was issued for may
// still use the API. A token outlives a kick (the user row is deleted) and an
// admin ban (recorded in the database), so the signature alone is not enough.
type AccountChecker interface {
	IsAccountActive(userID uint64, steamID string) (bool, error)
}

// AuthMiddleware creates a middleware that validates JWT tokens and checks
// that the account behind them still exists and is not banned.
func AuthMiddleware(jwtService *auth.JWTService, accounts AccountChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get the Authorization header
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Authorization header required",
			})
			return
		}

		// Check Bearer token format
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid authorization format. Use: Bearer <token>",
			})
			return
		}

		tokenString := parts[1]

		// Validate the token
		claims, err := jwtService.ValidateToken(tokenString)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid or expired token",
			})
			return
		}

		active, err := accounts.IsAccountActive(claims.UserID, claims.SteamID)
		if err != nil {
			log.Printf("Failed to check account %d: %v", claims.UserID, err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
				"error": "Failed to verify account",
			})
			return
		}
		if !active {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Account removed or banned",
			})
			return
		}

		// Store claims in context for handlers to use
		c.Set(ContextKeyClaims, claims)
		c.Next()
	}
}

// GetClaims retrieves the JWT claims from the Gin context
func GetClaims(c *gin.Context) (*auth.Claims, bool) {
	claims, exists := c.Get(ContextKeyClaims)
	if !exists {
		return nil, false
	}

	jwtClaims, ok := claims.(*auth.Claims)
	return jwtClaims, ok
}

// GetUserID retrieves the user ID from the Gin context
func GetUserID(c *gin.Context) (uint64, bool) {
	claims, ok := GetClaims(c)
	if !ok {
		return 0, false
	}
	return claims.UserID, true
}

// GetSteamID retrieves the Steam ID from the Gin context
func GetSteamID(c *gin.Context) (string, bool) {
	claims, ok := GetClaims(c)
	if !ok {
		return "", false
	}
	return claims.SteamID, true
}
