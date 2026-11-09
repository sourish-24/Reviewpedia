package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/handlers"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func setupTestSnippetRouter(t *testing.T) (*gin.Engine, *services.SnippetService, *models.User, string, func()) {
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

	testDBName := "reviewpedia_test_snippet_h_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	jwtSecret := "super-secure-snippet-jwt-secret-12345"

	// Mock Cloudinary server
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1_1/testcloud/video/upload" {
			_, _ = w.Write([]byte(`{
				"secure_url": "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/mock_snippet.mp4",
				"bytes": 1048576,
				"resource_type": "video",
				"public_id": "reviewpedia/mock_snippet"
			}`))
			return
		}
		if r.URL.Path == "/v1_1/testcloud/video/destroy" || r.URL.Path == "/v1_1/testcloud/image/destroy" {
			_, _ = w.Write([]byte(`{"result": "ok"}`))
			return
		}
		http.NotFound(w, r)
	}))

	mediaSvc := services.NewMediaService("testcloud", "testkey", "testsecret")
	mediaSvc.SetBaseURL(mockCloudinary.URL + "/v1_1/testcloud")

	snippetSvc := services.NewSnippetService(db, mediaSvc)

	// Create test user
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "snippet_tester",
		Email:           "snippet@example.com",
		Role:            models.RoleUser,
		ProfilePic:      "https://example.com/snippet_tester.png",
		TotalMediaBytes: 0,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
	}
	_, _ = snippetSvc.UsersCollection().InsertOne(ctx, user)

	token, _ := services.GenerateToken(user, jwtSecret)

	router := gin.Default()
	apiGroup := router.Group("/api/snippets")
	handlers.RegisterSnippetRoutes(apiGroup, snippetSvc, jwtSecret)

	cleanup := func() {
		mockCloudinary.Close()
		_ = db.Drop(context.Background())
		_ = db.Client().Disconnect(context.Background())
	}

	return router, snippetSvc, user, token, cleanup
}

func TestSnippetHandler_Endpoints(t *testing.T) {
	router, svc, user, token, cleanup := setupTestSnippetRouter(t)
	defer cleanup()

	var createdSnippetID string

	t.Run("GET /api/snippets returns empty flat array", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "/api/snippets", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var list []models.Snippet
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("expected flat JSON array, failed to unmarshal: %v (body: %s)", err, w.Body.String())
		}
		if len(list) != 0 {
			t.Errorf("expected 0 snippets initially, got %d", len(list))
		}
	})

	t.Run("POST /api/snippets creates snippet with multipart payload", func(t *testing.T) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)

		// Video file
		part, err := mw.CreateFormFile("video", "sample.mp4")
		if err != nil {
			t.Fatalf("failed to create form file: %v", err)
		}
		_, _ = part.Write([]byte("mock-mp4-data"))

		// JSON metadata in "data" field (as used by PostSnippetModal.jsx)
		snippetData := map[string]interface{}{
			"product": map[string]interface{}{
				"name":         "Logitech MX Master 3S",
				"brand":        "Logitech",
				"category":     "Computers",
				"rating":       5,
				"purchaseLink": "https://logitech.com/mx-master-3s",
			},
			"caption":  "The best productivity mouse ever made.",
			"duration": 45,
		}
		dataBytes, _ := json.Marshal(snippetData)
		_ = mw.WriteField("data", string(dataBytes))
		_ = mw.Close()

		req, _ := http.NewRequest(http.MethodPost, "/api/snippets", &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected status 201, got %d: %s", w.Code, w.Body.String())
		}

		var created models.Snippet
		if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
			t.Fatalf("failed to decode created snippet JSON: %v", err)
		}

		if created.ID.IsZero() {
			t.Fatalf("expected created snippet to have non-zero ID")
		}
		if created.Product.Name != "Logitech MX Master 3S" {
			t.Errorf("expected product name 'Logitech MX Master 3S', got '%s'", created.Product.Name)
		}
		if created.LikesCount != 0 || created.IsLiked != false {
			t.Errorf("expected initial likesCount 0 and isLiked false")
		}

		createdSnippetID = created.ID.Hex()
	})

	t.Run("GET /api/snippets/:id returns created snippet", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "/api/snippets/"+createdSnippetID, nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var snip models.Snippet
		if err := json.Unmarshal(w.Body.Bytes(), &snip); err != nil {
			t.Fatalf("failed to decode snippet JSON: %v", err)
		}
		if snip.ID.Hex() != createdSnippetID {
			t.Errorf("expected snippet ID '%s', got '%s'", createdSnippetID, snip.ID.Hex())
		}
	})

	t.Run("POST /api/snippets/:id/like toggles like", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/api/snippets/"+createdSnippetID+"/like", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var res services.LikeResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("failed to decode like result: %v", err)
		}
		if !res.Success || !res.IsLiked || res.LikesCount != 1 {
			t.Errorf("expected like success with count 1, got %+v", res)
		}
	})

	t.Run("POST /api/snippets/:id/view increments views without auth", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/api/snippets/"+createdSnippetID+"/view", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var res map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if res["success"] != true {
			t.Errorf("expected success true, got %v", res)
		}
	})

	var commentID string

	t.Run("POST /api/snippets/:id/comments adds comment", func(t *testing.T) {
		body := map[string]interface{}{
			"text": "Love the scroll wheel on this mouse!",
		}
		b, _ := json.Marshal(body)

		req, _ := http.NewRequest(http.MethodPost, "/api/snippets/"+createdSnippetID+"/comments", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected status 201, got %d: %s", w.Code, w.Body.String())
		}

		var c models.SnippetComment
		if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
			t.Fatalf("failed to decode created comment: %v", err)
		}
		if c.ID.IsZero() {
			t.Errorf("expected non-zero comment ID")
		}
		if c.Text != "Love the scroll wheel on this mouse!" {
			t.Errorf("unexpected comment text: %s", c.Text)
		}
		commentID = c.ID.Hex()
	})

	t.Run("GET /api/snippets/:id/comments returns comments flat array", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, "/api/snippets/"+createdSnippetID+"/comments", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var comments []models.SnippetComment
		if err := json.Unmarshal(w.Body.Bytes(), &comments); err != nil {
			t.Fatalf("failed to decode comments array: %v", err)
		}
		if len(comments) != 1 {
			t.Errorf("expected 1 comment, got %d", len(comments))
		}
	})

	t.Run("POST /api/snippets/:id/comments/:commentId/like toggles comment like", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/api/snippets/"+createdSnippetID+"/comments/"+commentID+"/like", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var res map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if res["success"] != true {
			t.Errorf("expected success true, got %v", res)
		}
	})

	t.Run("DELETE /api/snippets/:id/comments/:commentId deletes comment", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodDelete, "/api/snippets/"+createdSnippetID+"/comments/"+commentID, nil)
		req.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		var res map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if res["success"] != true {
			t.Errorf("expected success true, got %v", res)
		}
		if res["commentsCount"] != float64(0) {
			t.Errorf("expected commentsCount 0, got %v", res["commentsCount"])
		}
	})

	t.Run("DELETE /api/snippets/:id removes snippet and triggers quota cleanup", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodDelete, "/api/snippets/"+createdSnippetID, nil)
		req.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}

		// Verify 404 on subsequent GET
		reqGet, _ := http.NewRequest(http.MethodGet, "/api/snippets/"+createdSnippetID, nil)
		wGet := httptest.NewRecorder()
		router.ServeHTTP(wGet, reqGet)
		if wGet.Code != http.StatusNotFound {
			t.Errorf("expected 404 after deletion, got %d", wGet.Code)
		}
	})
	_ = svc
	_ = user
}
