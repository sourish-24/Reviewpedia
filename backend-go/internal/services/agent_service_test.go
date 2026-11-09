package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func setupTestAgentDB(t *testing.T) (*mongo.Database, func()) {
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

	testDBName := "reviewpedia_test_agent_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	cleanup := func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dropCancel()
		_ = db.Drop(dropCtx)
		if client := db.Client(); client != nil {
			_ = client.Disconnect(dropCtx)
		}
	}

	return db, cleanup
}

// createMockGeminiServer returns an httptest.Server simulating the Gemini 2.5 Flash generateContent API.
func createMockGeminiServer(t *testing.T, responseText string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST method, got %s", r.Method)
		}
		if !strings.Contains(r.URL.Path, "gemini-2.5-flash:generateContent") {
			t.Errorf("expected URL to contain gemini-2.5-flash:generateContent, got %s", r.URL.Path)
		}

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

func TestAgentService_HexagonSummary(t *testing.T) {
	expectedSummary := "Consumers in this geographic cluster praise battery life and sound quality, while expressing consistent frustration over charging cables."
	mockServer := createMockGeminiServer(t, expectedSummary)
	defer mockServer.Close()

	cfg := &config.Config{
		GeminiAPIKey: "test-gemini-key",
	}
	emailSvc := services.NewMockEmailService()
	svc := services.NewAgentServiceWithURL(nil, cfg, emailSvc, mockServer.URL)

	reviews := []services.HexagonReviewItem{
		{Rating: 5, Text: "Great sound quality and bass response!"},
		{Rating: 4, Text: "Battery lasts all day, very comfortable."},
		{Rating: 2, Text: "The charging cable broke after two weeks."},
	}

	ctx := context.Background()
	summary, err := svc.RunHexagonSummaryAgent(ctx, reviews)
	if err != nil {
		t.Fatalf("RunHexagonSummaryAgent failed: %v", err)
	}

	if summary != expectedSummary {
		t.Errorf("expected summary '%s', got '%s'", expectedSummary, summary)
	}
}

func TestAgentService_HexagonSummary_EmptyReviews(t *testing.T) {
	cfg := &config.Config{GeminiAPIKey: "test-gemini-key"}
	svc := services.NewAgentServiceWithURL(nil, cfg, services.NewMockEmailService(), "http://mock")

	ctx := context.Background()
	_, err := svc.RunHexagonSummaryAgent(ctx, []services.HexagonReviewItem{})
	if err == nil {
		t.Fatal("expected error for empty reviews, got nil")
	}
}

func TestAgentService_Prospecting_Success(t *testing.T) {
	db, cleanup := setupTestAgentDB(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Seed 12 reviews for brand "boAt" to qualify for prospecting (>= 10 reviews)
	revCol := db.Collection("reviews")
	for i := 0; i < 12; i++ {
		rev := models.Review{
			ID: bson.NewObjectID(),
			Product: models.ProductInfo{
				Name:  "boAt Rockerz 450",
				Brand: "boAt",
			},
			ReviewContent: models.ReviewContent{
				Title:  "Good Headphone",
				Text:   "Great bass and battery life.",
				Rating: 4.0,
			},
			Location: models.ReviewLocation{
				City:    "New Delhi",
				H3Index: "893da164ebfffff",
			},
			User: models.ReviewUser{
				Name: "User " + string(rune('A'+i)),
			},
			CreatedAt: time.Now().UTC(),
		}
		_, err := revCol.InsertOne(ctx, rev)
		if err != nil {
			t.Fatalf("failed to seed review: %v", err)
		}
	}

	geminiOutreachText := "Hi boAt Team,\n\nReviewpedia detected 12+ verified reviews in New Delhi with an average rating of 4.0/5.\n\nBest,\nThe Reviewpedia Intelligence Team"
	mockGemini := createMockGeminiServer(t, geminiOutreachText)
	defer mockGemini.Close()

	cfg := &config.Config{
		GeminiAPIKey: "test-gemini-key",
		ResendAPIKey: "test-resend-key",
	}
	mockEmail := services.NewMockEmailService()
	svc := services.NewAgentServiceWithURL(db, cfg, mockEmail, mockGemini.URL)

	demoEmail := "target-brand@example.com"
	results, err := svc.RunProspectingAgent(ctx, demoEmail)
	if err != nil {
		t.Fatalf("RunProspectingAgent failed: %v", err)
	}

	if len(results) == 0 {
		t.Fatal("expected at least 1 evaluated brand result, got 0")
	}

	res := results[0]
	if res.Brand != "boAt" {
		t.Errorf("expected brand 'boAt', got '%s'", res.Brand)
	}
	if res.Status != "Evaluated" {
		t.Errorf("expected status 'Evaluated', got '%s'", res.Status)
	}

	// Verify email dispatched to demoEmail, NEVER to sourishmusib@gmail.com
	if len(mockEmail.OutreachEmails) != 1 {
		t.Fatalf("expected 1 outreach email sent, got %d", len(mockEmail.OutreachEmails))
	}
	sentMail := mockEmail.OutreachEmails[0]
	if sentMail.To != demoEmail {
		t.Errorf("expected email sent to %s, got %s", demoEmail, sentMail.To)
	}
	if strings.Contains(sentMail.To, "sourishmusib") {
		t.Errorf("CRITICAL VIOLATION: email was sent to legacy sourishmusib: %s", sentMail.To)
	}

	// Verify MongoDB outreach_logs entry
	outreachCol := db.Collection("outreach_logs")
	var logEntry models.OutreachLog
	err = outreachCol.FindOne(ctx, bson.M{"brandName": "boAt"}).Decode(&logEntry)
	if err != nil {
		t.Fatalf("failed to find outreach log in MongoDB: %v", err)
	}
	if logEntry.Email != demoEmail {
		t.Errorf("expected log email %s, got %s", demoEmail, logEntry.Email)
	}
	if logEntry.Status != "sent" {
		t.Errorf("expected status 'sent', got '%s'", logEntry.Status)
	}
}

func TestAgentService_Prospecting_ResendSandboxGraceful(t *testing.T) {
	db, cleanup := setupTestAgentDB(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	revCol := db.Collection("reviews")
	for i := 0; i < 11; i++ {
		rev := models.Review{
			ID: bson.NewObjectID(),
			Product: models.ProductInfo{
				Name:  "Sony WH-1000XM5",
				Brand: "Sony",
			},
			ReviewContent: models.ReviewContent{
				Title:  "Noise Canceling",
				Text:   "Great NC",
				Rating: 4.5,
			},
			Location: models.ReviewLocation{
				City:    "Bengaluru",
				H3Index: "893da164ebfffff",
			},
			User: models.ReviewUser{
				Name: "Reviewer",
			},
			CreatedAt: time.Now().UTC(),
		}
		_, _ = revCol.InsertOne(ctx, rev)
	}

	mockGemini := createMockGeminiServer(t, "Sony briefing text")
	defer mockGemini.Close()

	cfg := &config.Config{
		GeminiAPIKey: "test-gemini-key",
		ResendAPIKey: "test-resend-key",
	}
	mockEmail := services.NewMockEmailService()
	// Simulate Resend sandbox domain rejection error
	mockEmail.SendError = errors.New("resend api error status 403: can only send testing emails to verified address")

	svc := services.NewAgentServiceWithURL(db, cfg, mockEmail, mockGemini.URL)

	results, err := svc.RunProspectingAgent(ctx, "unverified@sony.com")
	if err != nil {
		t.Fatalf("RunProspectingAgent should NOT return fatal error on sandbox failure: %v", err)
	}

	if len(results) == 0 {
		t.Fatal("expected evaluated result for Sony")
	}

	// Verify outreach log status is recorded as "simulated"
	outreachCol := db.Collection("outreach_logs")
	var logEntry models.OutreachLog
	err = outreachCol.FindOne(ctx, bson.M{"brandName": "Sony"}).Decode(&logEntry)
	if err != nil {
		t.Fatalf("failed to find outreach log in MongoDB: %v", err)
	}
	if logEntry.Status != "simulated" {
		t.Errorf("expected status 'simulated' due to sandbox error, got '%s'", logEntry.Status)
	}
}

func TestAgentService_DealIntelligence_Success(t *testing.T) {
	db, cleanup := setupTestAgentDB(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Seed B2B Client inactive for 10 days
	clientCol := db.Collection("b2b_clients")
	client := models.B2BClient{
		ID:           bson.NewObjectID(),
		ClientID:     "client-noise",
		CompanyName:  "Noise",
		ContactEmail: "b2b@gonoise.com",
		LastLogin:    time.Now().UTC().Add(-10 * 24 * time.Hour),
	}
	_, err := clientCol.InsertOne(ctx, client)
	if err != nil {
		t.Fatalf("failed to insert client: %v", err)
	}

	// Seed some reviews for Noise
	revCol := db.Collection("reviews")
	for i := 0; i < 3; i++ {
		rev := models.Review{
			ID: bson.NewObjectID(),
			Product: models.ProductInfo{
				Name:  "Noise ColorFit Pro",
				Brand: "Noise",
			},
			ReviewContent: models.ReviewContent{
				Rating: 3.0,
				Text:   "Battery drain issue.",
			},
			Location: models.ReviewLocation{
				City: "Mumbai",
			},
			CreatedAt: time.Now().UTC().Add(-2 * 24 * time.Hour),
		}
		_, _ = revCol.InsertOne(ctx, rev)
	}

	mockGemini := createMockGeminiServer(t, "Noise re-engagement briefing text")
	defer mockGemini.Close()

	cfg := &config.Config{
		GeminiAPIKey: "test-gemini-key",
	}
	mockEmail := services.NewMockEmailService()
	svc := services.NewAgentServiceWithURL(db, cfg, mockEmail, mockGemini.URL)

	demoEmail := "demo-deal@example.com"
	results, err := svc.RunDealIntelligenceAgent(ctx, demoEmail)
	if err != nil {
		t.Fatalf("RunDealIntelligenceAgent failed: %v", err)
	}

	if len(results) == 0 {
		t.Fatal("expected at least 1 deal intelligence result, got 0")
	}

	res := results[0]
	if res.Client != "Noise" {
		t.Errorf("expected client 'Noise', got '%s'", res.Client)
	}
	if res.Trigger != "Inactive 7+ days" {
		t.Errorf("expected trigger 'Inactive 7+ days', got '%s'", res.Trigger)
	}

	// Verify client lastReportSent was updated
	var updatedClient models.B2BClient
	err = clientCol.FindOne(ctx, bson.M{"client_id": "client-noise"}).Decode(&updatedClient)
	if err != nil {
		t.Fatalf("failed to fetch updated client: %v", err)
	}
	if updatedClient.LastReportSent == nil {
		t.Fatal("expected LastReportSent to be updated, got nil")
	}

	// Verify outreach log status is "report_sent" (or "simulated" if no Resend key)
	outreachCol := db.Collection("outreach_logs")
	var logEntry models.OutreachLog
	err = outreachCol.FindOne(ctx, bson.M{"brandName": "client-noise"}).Decode(&logEntry)
	if err != nil {
		t.Fatalf("failed to find outreach log in MongoDB: %v", err)
	}
	if logEntry.Status != "report_sent" && logEntry.Status != "simulated" {
		t.Errorf("expected status 'report_sent' or 'simulated', got '%s'", logEntry.Status)
	}
}
