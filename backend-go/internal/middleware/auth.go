package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"reviewpedia-backend/internal/services"
)

// extractToken extracts the JWT token from the "token" cookie or "Authorization: Bearer <token>" header.
func extractToken(c *gin.Context) string {
	// 1. Check cookies for token
	if cookie, err := c.Cookie("token"); err == nil && cookie != "" {
		return cookie
	}

	// 2. Fall back to Authorization header
	authHeader := c.GetHeader("Authorization")
	if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimPrefix(authHeader, "Bearer ")
	}

	return ""
}

// setClaimsToContext attaches extracted JWT claims to the Gin context.
func setClaimsToContext(c *gin.Context, claims *services.Claims) {
	c.Set("userId", claims.UserID)
	c.Set("id", claims.UserID)
	c.Set("username", claims.Username)
	c.Set("email", claims.Email)
	c.Set("role", claims.Role)
	c.Set("claims", claims)
	c.Set("user", claims)
}

// RequireAuth ensures a valid JWT token is present in cookies or Authorization header.
// Responds with 401 Unauthorized if missing or invalid.
func RequireAuth(jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := extractToken(c)
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "Access denied. No token provided.",
			})
			return
		}

		claims, err := services.ValidateToken(token, jwtSecret)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "Invalid token.",
			})
			return
		}

		setClaimsToContext(c, claims)
		c.Next()
	}
}

// OptionalAuth inspects cookies or headers for a JWT token without aborting if absent or invalid.
func OptionalAuth(jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := extractToken(c)
		if token != "" {
			if claims, err := services.ValidateToken(token, jwtSecret); err == nil {
				setClaimsToContext(c, claims)
			}
		}
		c.Next()
	}
}
