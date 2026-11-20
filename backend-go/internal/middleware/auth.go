package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"reviewpedia-backend/internal/models"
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

// ResolveLiveUser fetches the latest user record from MongoDB so role updates, bans, and deletions apply immediately.
func ResolveLiveUser(ctx context.Context, db *mongo.Database, userID string) (*models.User, error) {
	if db == nil || userID == "" {
		return nil, nil
	}
	var filter bson.M
	if oid, err := bson.ObjectIDFromHex(userID); err == nil {
		filter = bson.M{"_id": oid}
	} else {
		filter = bson.M{"_id": userID}
	}
	var user models.User
	if err := db.Collection("users").FindOne(ctx, filter).Decode(&user); err != nil {
		return nil, err
	}
	return &user, nil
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

func hydrateLiveClaims(ctx context.Context, db *mongo.Database, claims *services.Claims) (banned bool, banReason string, exists bool) {
	if db == nil {
		return false, "", true
	}
	liveUser, err := ResolveLiveUser(ctx, db, claims.UserID)
	if err != nil || liveUser == nil {
		return false, "", false
	}
	if liveUser.IsBanned {
		return true, liveUser.BanReason, true
	}
	claims.Username = liveUser.Username
	claims.Email = liveUser.Email
	claims.Role = liveUser.Role
	claims.ProfilePic = liveUser.ProfilePic
	claims.TotalMediaBytes = liveUser.TotalMediaBytes
	return false, "", true
}

// RequireAuth ensures a valid JWT token is present in cookies or Authorization header.
// When a database handle is provided, it also enforces live account existence, ban status, and roles.
func RequireAuth(jwtSecret string, dbOpt ...*mongo.Database) gin.HandlerFunc {
	var db *mongo.Database
	if len(dbOpt) > 0 {
		db = dbOpt[0]
	}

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

		banned, banReason, exists := hydrateLiveClaims(c.Request.Context(), db, claims)
		if !exists {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "Access denied. Account no longer exists.",
			})
			return
		}
		if banned {
			msg := "Your account has been banned."
			if banReason != "" {
				msg += " Reason: " + banReason
			}
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"banned":  true,
				"error":   msg,
			})
			return
		}

		setClaimsToContext(c, claims)
		c.Next()
	}
}

// OptionalAuth inspects cookies or headers for a JWT token without aborting if absent or invalid.
func OptionalAuth(jwtSecret string, dbOpt ...*mongo.Database) gin.HandlerFunc {
	var db *mongo.Database
	if len(dbOpt) > 0 {
		db = dbOpt[0]
	}

	return func(c *gin.Context) {
		token := extractToken(c)
		if token != "" {
			if claims, err := services.ValidateToken(token, jwtSecret); err == nil {
				banned, banReason, exists := hydrateLiveClaims(c.Request.Context(), db, claims)
				if banned {
					c.Set("isBanned", true)
					c.Set("banReason", banReason)
				} else if exists {
					setClaimsToContext(c, claims)
				}
			}
		}
		c.Next()
	}
}

// RequireMod ensures the authenticated user holds either moderator or admin role.
func RequireMod() gin.HandlerFunc {
	return func(c *gin.Context) {
		role := c.GetString("role")
		if role != models.RoleModerator && role != models.RoleAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"error":   "Moderator access required.",
			})
			return
		}
		c.Next()
	}
}

// RequireAdmin ensures the authenticated user holds admin role.
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetString("role") != models.RoleAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"error":   "Admin access required.",
			})
			return
		}
		c.Next()
	}
}
