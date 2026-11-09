package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestRequireAuth_MissingToken(t *testing.T) {
	jwtSecret := "my-secret-key"
	router := gin.New()
	router.Use(middleware.RequireAuth(jwtSecret))
	router.GET("/protected", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	req, _ := http.NewRequest(http.MethodGet, "/protected", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", w.Code)
	}
}

func TestRequireAuth_InvalidToken(t *testing.T) {
	jwtSecret := "my-secret-key"
	router := gin.New()
	router.Use(middleware.RequireAuth(jwtSecret))
	router.GET("/protected", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	req, _ := http.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer invalid-token-string")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", w.Code)
	}
}

func TestRequireAuth_ValidHeader(t *testing.T) {
	jwtSecret := "my-secret-key"
	user := &models.User{
		ID:       bson.NewObjectID(),
		Username: "bob",
		Email:    "bob@example.com",
		Role:     models.RoleUser,
	}
	token, _ := services.GenerateToken(user, jwtSecret)

	router := gin.New()
	router.Use(middleware.RequireAuth(jwtSecret))
	router.GET("/protected", func(c *gin.Context) {
		userId := c.GetString("userId")
		username := c.GetString("username")
		role := c.GetString("role")
		c.JSON(http.StatusOK, gin.H{
			"userId":   userId,
			"username": username,
			"role":     role,
		})
	})

	req, _ := http.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d. Body: %s", w.Code, w.Body.String())
	}
}

func TestRequireAuth_ValidCookie(t *testing.T) {
	jwtSecret := "my-secret-key"
	user := &models.User{
		ID:       bson.NewObjectID(),
		Username: "carol",
		Email:    "carol@example.com",
		Role:     models.RoleAdmin,
	}
	token, _ := services.GenerateToken(user, jwtSecret)

	router := gin.New()
	router.Use(middleware.RequireAuth(jwtSecret))
	router.GET("/protected", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"username": c.GetString("username")})
	})

	req, _ := http.NewRequest(http.MethodGet, "/protected", nil)
	req.AddCookie(&http.Cookie{
		Name:  "token",
		Value: token,
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with cookie, got %d", w.Code)
	}
}

func TestOptionalAuth(t *testing.T) {
	jwtSecret := "my-secret-key"

	setupRouter := func() *gin.Engine {
		r := gin.New()
		r.Use(middleware.OptionalAuth(jwtSecret))
		r.GET("/optional", func(c *gin.Context) {
			username := c.GetString("username")
			c.JSON(http.StatusOK, gin.H{"username": username})
		})
		return r
	}

	// 1. Without token: should still succeed with 200 and empty username
	r := setupRouter()
	req, _ := http.NewRequest(http.MethodGet, "/optional", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}

	// 2. With invalid token: should still succeed with 200 and empty username
	req, _ = http.NewRequest(http.MethodGet, "/optional", nil)
	req.Header.Set("Authorization", "Bearer invalid-token")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on invalid optional token, got %d", w.Code)
	}

	// 3. With valid token: should set username
	user := &models.User{
		ID:       bson.NewObjectID(),
		Username: "david",
		Email:    "david@example.com",
		Role:     models.RoleUser,
	}
	token, _ := services.GenerateToken(user, jwtSecret)

	req, _ = http.NewRequest(http.MethodGet, "/optional", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on valid optional token, got %d", w.Code)
	}
}
