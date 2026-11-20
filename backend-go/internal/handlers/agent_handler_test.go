package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

func setupTestAgentRouter(t *testing.T, geminiKey string, geminiURL string) (*gin.Engine, *services.AgentService, string, func()) {
	gin.SetMode(gin.TestMode)

	for _, path := range []string{"../../../backend/.env", "../../backend/.env", "../backend/.env", ".env"} {
		if _, err := os.Stat(path); err == nil {
			_ = godotenv.Load(path)
			break
		}
	}
	mongoURI := os.Getenv("MONGODB_URI")
	if mongoURI == "" {
		t.Skip("skipping test: MONGODB_URI not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	testDBName := "reviewpedia_test_agenth_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	jwtSecret := "super-secure-test-jwt-secret-agent-12345"
	cfg := &config.Config{
		GeminiAPIKey: geminiKey,
		JWTSecret:    jwtSecret,
	}

	mockEmail := services.NewMockEmailService()
	agentSvc := services.NewAgentServiceWithURL(db, cfg, mockEmail, geminiURL)

	router := gin.New()
	handlers.RegisterAgentRoutes(router.Group("/api/agents"), agentSvc, jwtSecret)

	// Generate a valid JWT token for auth
	now := time.Now()
	user := &models.User{
		ID:        bson.NewObjectID(),
		Username:  "agentuser",
		Email:     "agentuser@example.com",
		Role:      "user",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := db.Collection("users").InsertOne(ctx, user); err != nil {
		t.Fatalf("failed to insert test agent user: %v", err)
	}
	token, err := services.GenerateToken(user, jwtSecret)
	if err != nil {
		t.Fatalf("failed to generate auth token: %v", err)
	}

	cleanup := func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dropCancel()
		_ = db.Drop(dropCtx)
		if client := db.Client(); client != nil {
			_ = client.Disconnect(dropCtx)
		}
	}

	return router, agentSvc, token, cleanup
}

func createMockGeminiHTTP(responseText string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]interface{}{
			"candidates": []map[string]interface{}{
				{
					"content": map[string]interface{}{
						"role": "model",
						"parts": []map[string]interface{}{
							{
								"text": responseText,
							},
						},
					},
					"finishReason": "STOP",
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func TestAgentHandler_HexagonSummary_Public(t *testing.T) {
	mockGemini := createMockGeminiHTTP("Hyperlocal summary for Delhi hex: High satisfaction with audio.")
	defer mockGemini.Close()

	router, _, _, cleanup := setupTestAgentRouter(t, "test-gemini-key", mockGemini.URL)
	defer cleanup()

	// 1. Missing / invalid reviews array -> 400
	wInvalid := httptest.NewRecorder()
	reqInvalid, _ := http.NewRequest(http.MethodPost, "/api/agents/hexagon-summary", bytes.NewBufferString(`{}`))
	reqInvalid.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wInvalid, reqInvalid)
	if wInvalid.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty body, got %d", wInvalid.Code)
	}

	// 2. Valid reviews array -> 200 with { success: true, result }
	payload := map[string]interface{}{
		"reviews": []map[string]interface{}{
			{"rating": 5, "text": "Superb sound quality"},
			{"rating": 4, "text": "Battery life is very good"},
		},
	}
	bodyBytes, _ := json.Marshal(payload)
	wValid := httptest.NewRecorder()
	reqValid, _ := http.NewRequest(http.MethodPost, "/api/agents/hexagon-summary", bytes.NewBuffer(bodyBytes))
	reqValid.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wValid, reqValid)

	if wValid.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid hexagon-summary, got %d: %s", wValid.Code, wValid.Body.String())
	}

	var resp map[string]interface{}
	_ = json.Unmarshal(wValid.Body.Bytes(), &resp)
	if resp["success"] != true {
		t.Errorf("expected success: true, got %v", resp["success"])
	}
	result, ok := resp["result"].(string)
	if !ok || !strings.Contains(result, "High satisfaction") {
		t.Errorf("expected result string containing 'High satisfaction', got %v", resp["result"])
	}
}

func TestAgentHandler_MissingGeminiAPIKey(t *testing.T) {
	router, _, token, cleanup := setupTestAgentRouter(t, "", "http://mock")
	defer cleanup()

	// Should return 400 with error.message "Missing GEMINI_API_KEY in .env"
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/api/agents/prospecting", bytes.NewBufferString(`{"demoEmail":"test@brand.com"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing GEMINI_API_KEY, got %d: %s", w.Code, w.Body.String())
	}

	var errResp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	errObj, ok := errResp["error"].(map[string]interface{})
	if !ok || !strings.Contains(errObj["message"].(string), "Missing GEMINI_API_KEY") {
		t.Errorf("expected error.message to mention GEMINI_API_KEY, got: %v", errResp)
	}
}

func TestAgentHandler_Prospecting_AuthRequired(t *testing.T) {
	mockGemini := createMockGeminiHTTP("boAt prospecting briefing")
	defer mockGemini.Close()

	router, _, token, cleanup := setupTestAgentRouter(t, "test-gemini-key", mockGemini.URL)
	defer cleanup()

	// 1. Without Auth -> 401
	wNoAuth := httptest.NewRecorder()
	reqNoAuth, _ := http.NewRequest(http.MethodPost, "/api/agents/prospecting", bytes.NewBufferString(`{"demoEmail":"test@brand.com"}`))
	reqNoAuth.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wNoAuth, reqNoAuth)

	if wNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated prospecting call, got %d", wNoAuth.Code)
	}

	// 2. With Auth -> 200
	wAuth := httptest.NewRecorder()
	reqAuth, _ := http.NewRequest(http.MethodPost, "/api/agents/prospecting", bytes.NewBufferString(`{"demoEmail":"test@brand.com"}`))
	reqAuth.Header.Set("Content-Type", "application/json")
	reqAuth.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wAuth, reqAuth)

	if wAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated prospecting call, got %d: %s", wAuth.Code, wAuth.Body.String())
	}

	var resp map[string]interface{}
	_ = json.Unmarshal(wAuth.Body.Bytes(), &resp)
	if resp["success"] != true {
		t.Errorf("expected success: true, got %v", resp["success"])
	}
}

func TestAgentHandler_DealIntelligence_AuthRequired(t *testing.T) {
	mockGemini := createMockGeminiHTTP("Deal intelligence briefing")
	defer mockGemini.Close()

	router, _, token, cleanup := setupTestAgentRouter(t, "test-gemini-key", mockGemini.URL)
	defer cleanup()

	// 1. Without Auth -> 401
	wNoAuth := httptest.NewRecorder()
	reqNoAuth, _ := http.NewRequest(http.MethodPost, "/api/agents/deal-intelligence", bytes.NewBufferString(`{"demoEmail":"demo@client.com"}`))
	reqNoAuth.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wNoAuth, reqNoAuth)

	if wNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated deal intelligence call, got %d", wNoAuth.Code)
	}

	// 2. With Auth -> 200
	wAuth := httptest.NewRecorder()
	reqAuth, _ := http.NewRequest(http.MethodPost, "/api/agents/deal-intelligence", bytes.NewBufferString(`{"demoEmail":"demo@client.com"}`))
	reqAuth.Header.Set("Content-Type", "application/json")
	reqAuth.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wAuth, reqAuth)

	if wAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated deal intelligence call, got %d: %s", wAuth.Code, wAuth.Body.String())
	}

	var resp map[string]interface{}
	_ = json.Unmarshal(wAuth.Body.Bytes(), &resp)
	if resp["success"] != true {
		t.Errorf("expected success: true, got %v", resp["success"])
	}
}
