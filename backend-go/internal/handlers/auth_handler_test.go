package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"
	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/handlers"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func setupTestApp(t *testing.T) (*gin.Engine, *services.AuthService) {
	for _, path := range []string{"../../../backend/.env", "../../backend/.env", "../backend/.env", ".env"} {
		if _, err := os.Stat(path); err == nil {
			_ = godotenv.Load(path)
			break
		}
	}
	mongoURI := os.Getenv("MONGODB_URI")
	if mongoURI == "" {
		t.Skip("skipping integration test: MONGODB_URI not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	testDBName := "reviewpedia_test_handler"
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	cfg := &config.Config{
		JWTSecret:    "super-secret-test-jwt-key",
		ResendAPIKey: "",
		GinMode:      "test",
	}

	mockEmailSvc := services.NewMockEmailService()
	authSvc := services.NewAuthService(db, cfg, mockEmailSvc)

	router := gin.New()
	apiGroup := router.Group("/api/auth")
	handlers.RegisterRoutes(apiGroup, authSvc)

	return router, authSvc
}

func TestAuthHandler_SendSignupOtp(t *testing.T) {
	router, _ := setupTestApp(t)

	// Missing email
	body, _ := json.Marshal(map[string]string{
		"username": "testuser",
	})
	req, _ := http.NewRequest(http.MethodPost, "/api/auth/send-signup-otp", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for missing email, got %d", w.Code)
	}

	// Valid payload
	uniqueEmail := "signup_otp_" + bson.NewObjectID().Hex() + "@example.com"
	body, _ = json.Marshal(map[string]string{
		"email":    uniqueEmail,
		"username": "user" + bson.NewObjectID().Hex(),
	})
	req, _ = http.NewRequest(http.MethodPost, "/api/auth/send-signup-otp", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for valid signup otp request, got %d. Body: %s", w.Code, w.Body.String())
	}
}

func TestAuthHandler_RegisterAndLoginAndLogout(t *testing.T) {
	router, authSvc := setupTestApp(t)
	ctx := context.Background()

	uniqueEmail := "reg_test_" + bson.NewObjectID().Hex() + "@example.com"
	uniqueUsername := "user_" + bson.NewObjectID().Hex()
	password := "Password123!"

	// Request OTP
	err := authSvc.SendSignupOtp(ctx, uniqueEmail, uniqueUsername)
	if err != nil {
		t.Fatalf("failed to send signup otp: %v", err)
	}
	otpRec, err := authSvc.GetOtpRecord(ctx, uniqueEmail, models.OtpPurposeSignup)
	if err != nil {
		t.Fatalf("failed to get otp record: %v", err)
	}

	// Register with OTP
	regBody, _ := json.Marshal(map[string]string{
		"username": uniqueUsername,
		"email":    uniqueEmail,
		"password": password,
		"otp":      otpRec.OTP,
	})
	req, _ := http.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBuffer(regBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for register, got %d. Body: %s", w.Code, w.Body.String())
	}

	// Verify Set-Cookie header contains token
	cookieHeader := w.Header().Get("Set-Cookie")
	if cookieHeader == "" {
		t.Fatal("expected Set-Cookie header in registration response")
	}

	// Login
	loginBody, _ := json.Marshal(map[string]string{
		"email":    uniqueEmail,
		"password": password,
	})
	req, _ = http.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBuffer(loginBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for login, got %d. Body: %s", w.Code, w.Body.String())
	}

	var loginResp struct {
		Success bool        `json:"success"`
		Token   string      `json:"token"`
		User    models.User `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &loginResp)
	if !loginResp.Success || loginResp.Token == "" {
		t.Fatalf("login response invalid: %s", w.Body.String())
	}

	// Test GET /api/auth/me with Bearer token
	req, _ = http.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for me with token, got %d", w.Code)
	}

	// Test GET /api/auth/me without token -> returns success: false, user: null
	req, _ = http.NewRequest(http.MethodGet, "/api/auth/me", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for me without token, got %d", w.Code)
	}
	var meResp struct {
		Success bool         `json:"success"`
		User    *models.User `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &meResp)
	if meResp.Success || meResp.User != nil {
		t.Fatalf("expected success:false and user:nil for unauthenticated /me, got %s", w.Body.String())
	}

	// Test GET /api/auth/user/:username
	req, _ = http.NewRequest(http.MethodGet, "/api/auth/user/"+uniqueUsername, nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for getUserByUsername, got %d", w.Code)
	}

	// Test Logout
	req, _ = http.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for logout, got %d", w.Code)
	}

	// Test PUT /api/auth/profile
	updatedUsername := uniqueUsername + "_edit"
	profileBody, _ := json.Marshal(map[string]string{
		"username":   updatedUsername,
		"profilePic": "https://example.com/newpic.jpg",
	})
	req, _ = http.NewRequest(http.MethodPut, "/api/auth/profile", bytes.NewBuffer(profileBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for profile update, got %d. Body: %s", w.Code, w.Body.String())
	}

	// Test POST /api/auth/send-email-update-otp
	newEmail := "new_email_" + bson.NewObjectID().Hex() + "@example.com"
	emailUpdateBody, _ := json.Marshal(map[string]string{
		"newEmail": newEmail,
	})
	req, _ = http.NewRequest(http.MethodPost, "/api/auth/send-email-update-otp", bytes.NewBuffer(emailUpdateBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for send-email-update-otp, got %d. Body: %s", w.Code, w.Body.String())
	}

	// Test POST /api/auth/send-forgot-password-otp
	forgotBody, _ := json.Marshal(map[string]string{
		"email": uniqueEmail,
	})
	req, _ = http.NewRequest(http.MethodPost, "/api/auth/send-forgot-password-otp", bytes.NewBuffer(forgotBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for send-forgot-password-otp, got %d. Body: %s", w.Code, w.Body.String())
	}

	forgotOtpRec, err := authSvc.GetOtpRecord(ctx, uniqueEmail, models.OtpPurposeForgotPassword)
	if err != nil {
		t.Fatalf("failed retrieving forgot password otp: %v", err)
	}

	// Test POST /api/auth/reset-password
	resetBody, _ := json.Marshal(map[string]string{
		"email":       uniqueEmail,
		"otp":         forgotOtpRec.OTP,
		"newPassword": "NewSuperPassword123!",
	})
	req, _ = http.NewRequest(http.MethodPost, "/api/auth/reset-password", bytes.NewBuffer(resetBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for reset-password, got %d. Body: %s", w.Code, w.Body.String())
	}

	// Test DELETE /api/auth/account
	delBody, _ := json.Marshal(map[string]string{
		"email": uniqueEmail,
	})
	req, _ = http.NewRequest(http.MethodDelete, "/api/auth/account", bytes.NewBuffer(delBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for delete account, got %d. Body: %s", w.Code, w.Body.String())
	}
}
