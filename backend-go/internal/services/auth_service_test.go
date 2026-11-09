package services_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"
	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func TestPasswordHashing(t *testing.T) {
	password := "SecretPassword123!"

	hash, err := services.HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	if hash == password {
		t.Fatal("hash should not equal raw password")
	}

	if !services.ComparePassword(hash, password) {
		t.Fatal("expected ComparePassword to return true for matching password")
	}

	if services.ComparePassword(hash, "WrongPassword") {
		t.Fatal("expected ComparePassword to return false for non-matching password")
	}
}

func TestJWTGenerationAndValidation(t *testing.T) {
	jwtSecret := "test-secret-key-for-jwt-signing"
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "alice",
		Email:           "alice@example.com",
		Role:            models.RoleUser,
		ProfilePic:      "https://example.com/alice.png",
		TotalMediaBytes: 1024,
	}

	token, err := services.GenerateToken(user, jwtSecret)
	if err != nil {
		t.Fatalf("failed to generate token: %v", err)
	}

	claims, err := services.ValidateToken(token, jwtSecret)
	if err != nil {
		t.Fatalf("failed to validate token: %v", err)
	}

	if claims.UserID != user.ID.Hex() {
		t.Errorf("expected claims.UserID = %s, got %s", user.ID.Hex(), claims.UserID)
	}
	if claims.Username != user.Username {
		t.Errorf("expected claims.Username = %s, got %s", user.Username, claims.Username)
	}
	if claims.Email != user.Email {
		t.Errorf("expected claims.Email = %s, got %s", user.Email, claims.Email)
	}
	if claims.Role != user.Role {
		t.Errorf("expected claims.Role = %s, got %s", user.Role, claims.Role)
	}

	// Validate with wrong secret
	_, err = services.ValidateToken(token, "different-wrong-secret")
	if err == nil {
		t.Fatal("expected error validating token with incorrect secret")
	}

	// Validate invalid token string
	_, err = services.ValidateToken("invalid.token.string", jwtSecret)
	if err == nil {
		t.Fatal("expected error validating malformed token")
	}
}

func TestGenerateOTP(t *testing.T) {
	otp, err := services.GenerateOTP()
	if err != nil {
		t.Fatalf("GenerateOTP returned error: %v", err)
	}

	if len(otp) != 6 {
		t.Fatalf("expected 6-digit OTP, got length %d (%s)", len(otp), otp)
	}

	for _, ch := range otp {
		if ch < '0' || ch > '9' {
			t.Fatalf("expected only digits in OTP, got %c", ch)
		}
	}
}

func TestResendEmailService_HTTP(t *testing.T) {
	var capturedAuth string
	var capturedBody map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id": "msg_12345"}`))
	}))
	defer server.Close()

	emailSvc := services.NewResendEmailServiceWithURL("re_test_key_123", "Reviewpedia <test@reviewpedia.org>", server.URL)
	err := emailSvc.SendOtpEmail("test@example.com", "123456", models.OtpPurposeSignup, "alice")
	if err != nil {
		t.Fatalf("expected SendOtpEmail to succeed, got %v", err)
	}

	if capturedAuth != "Bearer re_test_key_123" {
		t.Errorf("expected Bearer re_test_key_123, got %s", capturedAuth)
	}

	if toSlice, ok := capturedBody["to"].([]interface{}); !ok || len(toSlice) == 0 || toSlice[0] != "test@example.com" {
		t.Errorf("expected to=[test@example.com], got %v", capturedBody["to"])
	}
}

func TestResendEmailService_NoAPIKey(t *testing.T) {
	// Should log gracefully and not return error when API key is empty
	emailSvc := services.NewResendEmailService("", "Reviewpedia <test@reviewpedia.org>")
	err := emailSvc.SendOtpEmail("test@example.com", "123456", models.OtpPurposeSignup, "alice")
	if err != nil {
		t.Fatalf("expected SendOtpEmail with empty API key to succeed (log only), got %v", err)
	}
}

func setupTestDB(t *testing.T) *services.AuthService {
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

	testDBName := "reviewpedia_test_auth"
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	cfg := &config.Config{
		JWTSecret:    "super-secret-test-jwt-key",
		ResendAPIKey: "",
	}

	mockEmailSvc := services.NewMockEmailService()
	svc := services.NewAuthService(db, cfg, mockEmailSvc)
	return svc
}

func TestAuthService_FullLifecycle(t *testing.T) {
	svc := setupTestDB(t)
	ctx := context.Background()

	testEmail := "testuser_lifecycle_" + bson.NewObjectID().Hex() + "@example.com"
	testUsername := "user_" + bson.NewObjectID().Hex()
	testPassword := "SecurePass123!"

	// 1. Send Signup OTP
	err := svc.SendSignupOtp(ctx, testEmail, testUsername)
	if err != nil {
		t.Fatalf("SendSignupOtp failed: %v", err)
	}

	// 2. Fetch OTP from DB to test verification
	otpRecord, err := svc.GetOtpRecord(ctx, testEmail, models.OtpPurposeSignup)
	if err != nil {
		t.Fatalf("failed to retrieve created OTP: %v", err)
	}

	// 3. Register user with wrong OTP -> should fail
	_, _, err = svc.Register(ctx, testUsername, testEmail, testPassword, "999999")
	if err == nil {
		t.Fatal("expected Register with wrong OTP to fail")
	}

	// 4. Register user with valid OTP -> should succeed
	user, token, err := svc.Register(ctx, testUsername, testEmail, testPassword, otpRecord.OTP)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if user.Username != testUsername || token == "" {
		t.Fatalf("unexpected user or empty token: user=%v, token=%s", user, token)
	}

	// 5. Login with invalid password
	_, _, err = svc.Login(ctx, testEmail, "WrongPassword!")
	if err == nil {
		t.Fatal("expected Login with wrong password to fail")
	}

	// 6. Login with correct credentials
	loggedInUser, loginToken, err := svc.Login(ctx, testEmail, testPassword)
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if loggedInUser.ID != user.ID || loginToken == "" {
		t.Fatalf("unexpected login result: %v", loggedInUser)
	}

	// 7. Update profile (username change)
	newUsername := testUsername + "_updated"
	updatedUser, _, err := svc.UpdateProfile(ctx, user.ID.Hex(), services.ProfileUpdateRequest{
		Username: newUsername,
	})
	if err != nil {
		t.Fatalf("UpdateProfile failed: %v", err)
	}
	if updatedUser.Username != newUsername {
		t.Fatalf("expected updated username %s, got %s", newUsername, updatedUser.Username)
	}

	// 8. Forgot Password & Reset
	err = svc.SendForgotPasswordOtp(ctx, testEmail)
	if err != nil {
		t.Fatalf("SendForgotPasswordOtp failed: %v", err)
	}
	forgotOtpRecord, err := svc.GetOtpRecord(ctx, testEmail, models.OtpPurposeForgotPassword)
	if err != nil {
		t.Fatalf("failed to retrieve forgot password OTP: %v", err)
	}

	newPassword := "BrandNewPass123!"
	_, _, err = svc.ResetPassword(ctx, testEmail, forgotOtpRecord.OTP, newPassword)
	if err != nil {
		t.Fatalf("ResetPassword failed: %v", err)
	}

	// Verify login with new password works
	_, _, err = svc.Login(ctx, testEmail, newPassword)
	if err != nil {
		t.Fatalf("Login with reset password failed: %v", err)
	}

	// 9. Delete Account
	err = svc.DeleteAccount(ctx, user.ID.Hex(), testEmail)
	if err != nil {
		t.Fatalf("DeleteAccount failed: %v", err)
	}

	// Verify user no longer found
	_, err = svc.GetUserByID(ctx, user.ID.Hex())
	if err == nil {
		t.Fatal("expected user to be deleted, but still found")
	}
}

func TestAuthService_OtpAttemptsLimit(t *testing.T) {
	svc := setupTestDB(t)
	ctx := context.Background()

	testEmail := "otp_limit_" + bson.NewObjectID().Hex() + "@example.com"
	testUsername := "limituser"

	err := svc.SendSignupOtp(ctx, testEmail, testUsername)
	if err != nil {
		t.Fatalf("SendSignupOtp failed: %v", err)
	}

	// Fail 5 times with wrong OTP
	for i := 0; i < 5; i++ {
		err = svc.VerifyAndConsumeOtp(ctx, testEmail, "000000", models.OtpPurposeSignup)
		if err == nil {
			t.Fatalf("expected error on attempt %d, got nil", i+1)
		}
	}

	// 6th attempt should report "Too many incorrect attempts" or record deleted
	err = svc.VerifyAndConsumeOtp(ctx, testEmail, "000000", models.OtpPurposeSignup)
	if err == nil {
		t.Fatal("expected error on 6th attempt, got nil")
	}

	// Record should now be deleted
	_, err = svc.GetOtpRecord(ctx, testEmail, models.OtpPurposeSignup)
	if err == nil {
		t.Fatal("expected OTP record to be deleted after exceeding attempts")
	}
}

func TestAuthService_CascadeOperations(t *testing.T) {
	svc := setupTestDB(t)
	ctx := context.Background()

	testEmail := "cascade_" + bson.NewObjectID().Hex() + "@example.com"
	username1 := "origuser_" + bson.NewObjectID().Hex()
	username2 := "newuser_" + bson.NewObjectID().Hex()
	password := "Secret123!"

	_ = svc.SendSignupOtp(ctx, testEmail, username1)
	otpRec, _ := svc.GetOtpRecord(ctx, testEmail, models.OtpPurposeSignup)
	user, _, err := svc.Register(ctx, username1, testEmail, password, otpRec.OTP)
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}

	// Insert mock review for user
	reviewCol := svc.Config() // let's access database directly
	_ = reviewCol
	// Access database via svc: let's insert test review, conversation, message
	_ = godotenv.Load("../../../backend/.env", "../../backend/.env", "../backend/.env", ".env")
	db, err := database.Connect(ctx, os.Getenv("MONGODB_URI"), "reviewpedia_test_auth")
	if err != nil {
		t.Fatalf("connect test db failed: %v", err)
	}

	reviewDoc := bson.M{
		"_id": bson.NewObjectID(),
		"user": bson.M{
			"id":   user.ID.Hex(),
			"name": username1,
		},
		"title": "Test Review",
	}
	_, err = db.Collection("reviews").InsertOne(ctx, reviewDoc)
	if err != nil {
		t.Fatalf("insert review failed: %v", err)
	}

	convoID := bson.NewObjectID()
	convoDoc := bson.M{
		"_id":          convoID,
		"participants": []string{user.ID.Hex(), "other_user_id"},
	}
	_, err = db.Collection("conversations").InsertOne(ctx, convoDoc)
	if err != nil {
		t.Fatalf("insert convo failed: %v", err)
	}

	msgDoc := bson.M{
		"_id":            bson.NewObjectID(),
		"conversationId": convoID,
		"sender":         user.ID.Hex(),
		"text":           "Hello world",
	}
	_, err = db.Collection("messages").InsertOne(ctx, msgDoc)
	if err != nil {
		t.Fatalf("insert message failed: %v", err)
	}

	// 1. Update Profile (username change) -> should cascade to reviews
	_, _, err = svc.UpdateProfile(ctx, user.ID.Hex(), services.ProfileUpdateRequest{
		Username: username2,
	})
	if err != nil {
		t.Fatalf("UpdateProfile failed: %v", err)
	}

	type reviewDocType struct {
		User struct {
			ID   string `bson:"id"`
			Name string `bson:"name"`
		} `bson:"user"`
	}
	var foundReview reviewDocType
	err = db.Collection("reviews").FindOne(ctx, bson.M{"_id": reviewDoc["_id"]}).Decode(&foundReview)
	if err != nil {
		t.Fatalf("review not found: %v", err)
	}
	if foundReview.User.Name != username2 {
		t.Fatalf("expected review user.name to be updated to %s, got %s", username2, foundReview.User.Name)
	}

	// 2. Delete Account -> should delete review, convo, message, and user
	err = svc.DeleteAccount(ctx, user.ID.Hex(), testEmail)
	if err != nil {
		t.Fatalf("DeleteAccount failed: %v", err)
	}

	// Verify reviews deleted
	count, _ := db.Collection("reviews").CountDocuments(ctx, bson.M{"_id": reviewDoc["_id"]})
	if count != 0 {
		t.Errorf("expected review to be deleted, count=%d", count)
	}

	// Verify conversation deleted
	count, _ = db.Collection("conversations").CountDocuments(ctx, bson.M{"_id": convoID})
	if count != 0 {
		t.Errorf("expected conversation to be deleted, count=%d", count)
	}

	// Verify message deleted
	count, _ = db.Collection("messages").CountDocuments(ctx, bson.M{"_id": msgDoc["_id"]})
	if count != 0 {
		t.Errorf("expected message to be deleted, count=%d", count)
	}
}
