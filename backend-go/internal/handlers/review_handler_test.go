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

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/handlers"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func setupTestReviewRouter(t *testing.T) (*gin.Engine, *services.ReviewService, *services.AuthService, *models.User, string, func()) {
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

	testDBName := "reviewpedia_test_handler_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	jwtSecret := "super-secure-test-jwt-secret-key-12345"

	// Mock Cloudinary server
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1_1/testcloud/image/upload" || r.URL.Path == "/v1_1/testcloud/video/upload" {
			_, _ = w.Write([]byte(`{
				"secure_url": "https://res.cloudinary.com/testcloud/image/upload/reviewpedia/mock.jpg",
				"bytes": 2048,
				"resource_type": "image",
				"public_id": "reviewpedia/mock"
			}`))
			return
		}
		if r.URL.Path == "/v1_1/testcloud/image/destroy" || r.URL.Path == "/v1_1/testcloud/video/destroy" {
			_, _ = w.Write([]byte(`{"result": "ok"}`))
			return
		}
		http.NotFound(w, r)
	}))

	mediaSvc := services.NewMediaService("testcloud", "testkey", "testsecret")
	mediaSvc.SetBaseURL(mockCloudinary.URL + "/v1_1/testcloud")

	cfg := &config.Config{
		JWTSecret: jwtSecret,
	}
	authSvc := services.NewAuthService(db, cfg, services.NewMockEmailService())
	reviewSvc := services.NewReviewService(db, mediaSvc)

	// Create test user
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "handler_user",
		Email:           "handler@example.com",
		Role:            models.RoleUser,
		ProfilePic:      "https://example.com/handler_user.png",
		TotalMediaBytes: 0,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
	}
	_, _ = reviewSvc.UsersCollection().InsertOne(ctx, user)

	token, _ := services.GenerateToken(user, jwtSecret)

	router := gin.Default()
	apiGroup := router.Group("/api/reviews")
	handlers.RegisterReviewRoutes(apiGroup, reviewSvc, jwtSecret)

	cleanup := func() {
		mockCloudinary.Close()
		_ = db.Drop(context.Background())
	}

	return router, reviewSvc, authSvc, user, token, cleanup
}

func TestReviewHandler_GlobalConstraint_FlatArray(t *testing.T) {
	router, reviewSvc, _, user, _, cleanup := setupTestReviewRouter(t)
	defer cleanup()
	ctx := context.Background()

	// Initially no reviews: GET /api/reviews MUST return [] (a flat JSON array, NOT an object)
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/reviews", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	// Verify root JSON is an array []
	var arr []interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &arr); err != nil {
		t.Fatalf("GET /api/reviews did NOT return a flat JSON array! Body: %s, Error: %v", w.Body.String(), err)
	}
	if len(arr) != 0 {
		t.Fatalf("expected empty array, got %d items", len(arr))
	}

	// Insert one review
	rev, err := reviewSvc.CreateReview(ctx, services.CreateReviewInput{
		Product: models.ProductInfo{
			Name:     "Test Headset",
			Category: "Audio",
		},
		ReviewContent: models.ReviewContent{
			Text:   "Great audio quality",
			Rating: 5.0,
		},
		Location: models.ReviewLocation{
			City: "Bangalore",
			Lat:  12.9716,
			Lng:  77.5946,
		},
	}, nil, user.ID.Hex(), user.Username)
	if err != nil {
		t.Fatalf("CreateReview failed: %v", err)
	}

	// Request again: must return flat array with 1 item
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodGet, "/api/reviews", nil)
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w2.Code)
	}

	var arr2 []map[string]interface{}
	if err := json.Unmarshal(w2.Body.Bytes(), &arr2); err != nil {
		t.Fatalf("expected JSON array of reviews, got: %v", err)
	}
	if len(arr2) != 1 {
		t.Fatalf("expected 1 review in array, got %d", len(arr2))
	}

	item := arr2[0]
	// Verify required fields: id, _id, product, review, user, location, analytics, likes, commentsCount, metadata
	if item["id"] != rev.ID.Hex() || item["_id"] != rev.ID.Hex() {
		t.Errorf("expected id and _id = %s, got id=%v, _id=%v", rev.ID.Hex(), item["id"], item["_id"])
	}
	if item["commentsCount"] == nil {
		t.Errorf("expected commentsCount to be present")
	}
	if item["user"] == nil {
		t.Errorf("expected user object to be present")
	}
}

func TestReviewHandler_GetMyReviews_AuthAndFlatArray(t *testing.T) {
	router, _, _, _, token, cleanup := setupTestReviewRouter(t)
	defer cleanup()

	// 1. Without auth -> MUST fail with 401
	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest(http.MethodGet, "/api/reviews/my", nil)
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for /api/reviews/my without token, got %d", w1.Code)
	}

	// 2. With auth -> MUST succeed and return flat JSON array []
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodGet, "/api/reviews/my", nil)
	req2.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /api/reviews/my with token, got %d: %s", w2.Code, w2.Body.String())
	}

	var myReviews []interface{}
	if err := json.Unmarshal(w2.Body.Bytes(), &myReviews); err != nil {
		t.Fatalf("expected flat JSON array from /api/reviews/my, got: %v", err)
	}
}

func TestReviewHandler_FullCRUDLifecycle(t *testing.T) {
	router, _, _, _, token, cleanup := setupTestReviewRouter(t)
	defer cleanup()

	// 1. Create Review with multipart form and "data" JSON
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)

	jsonData := `{
		"product": {
			"name": "Sony A7 IV",
			"brand": "Sony",
			"category": "Cameras"
		},
		"review": {
			"text": "Exceptional hybrid camera for photos and 4k 60p video.",
			"rating": 4.8
		},
		"location": {
			"city": "Tokyo",
			"lat": 35.6762,
			"lng": 139.6503
		}
	}`
	_ = writer.WriteField("data", jsonData)
	part, _ := writer.CreateFormFile("images", "camera.jpg")
	_, _ = part.Write([]byte("fake camera image data"))
	_ = writer.Close()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/api/reviews", &b)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created from POST /api/reviews, got %d: %s", w.Code, w.Body.String())
	}

	var createdReview map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &createdReview)
	reviewID, ok := createdReview["id"].(string)
	if !ok || reviewID == "" {
		t.Fatalf("expected valid review ID, got %v", createdReview["id"])
	}

	// 2. GET /api/reviews/:id
	wGet := httptest.NewRecorder()
	reqGet, _ := http.NewRequest(http.MethodGet, "/api/reviews/"+reviewID, nil)
	router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("GET /api/reviews/:id failed with code %d: %s", wGet.Code, wGet.Body.String())
	}

	// 3. POST /api/reviews/:id/like
	wLike := httptest.NewRecorder()
	reqLike, _ := http.NewRequest(http.MethodPost, "/api/reviews/"+reviewID+"/like", nil)
	reqLike.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wLike, reqLike)
	if wLike.Code != http.StatusOK {
		t.Fatalf("POST /api/reviews/:id/like failed: %d: %s", wLike.Code, wLike.Body.String())
	}
	var likeResp map[string]interface{}
	_ = json.Unmarshal(wLike.Body.Bytes(), &likeResp)
	if likeResp["isLiked"] != true || likeResp["likesCount"] != float64(1) {
		t.Errorf("unexpected like response: %v", likeResp)
	}

	// 4. POST /api/reviews/:id/comments
	commentPayload, _ := json.Marshal(map[string]string{
		"text": "Stunning image sensor!",
	})
	wComment := httptest.NewRecorder()
	reqComment, _ := http.NewRequest(http.MethodPost, "/api/reviews/"+reviewID+"/comments", bytes.NewReader(commentPayload))
	reqComment.Header.Set("Content-Type", "application/json")
	reqComment.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wComment, reqComment)
	if wComment.Code != http.StatusCreated {
		t.Fatalf("POST comments failed with %d: %s", wComment.Code, wComment.Body.String())
	}
	var createdComment map[string]interface{}
	_ = json.Unmarshal(wComment.Body.Bytes(), &createdComment)
	commentID := createdComment["id"].(string)

	// 5. GET /api/reviews/:id/comments
	wGetComments := httptest.NewRecorder()
	reqGetComments, _ := http.NewRequest(http.MethodGet, "/api/reviews/"+reviewID+"/comments", nil)
	router.ServeHTTP(wGetComments, reqGetComments)
	if wGetComments.Code != http.StatusOK {
		t.Fatalf("GET comments failed with %d", wGetComments.Code)
	}
	var commentsArr []map[string]interface{}
	_ = json.Unmarshal(wGetComments.Body.Bytes(), &commentsArr)
	if len(commentsArr) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(commentsArr))
	}

	// 6. DELETE /api/reviews/:id/comments/:commentId
	wDelComment := httptest.NewRecorder()
	reqDelComment, _ := http.NewRequest(http.MethodDelete, "/api/reviews/"+reviewID+"/comments/"+commentID, nil)
	reqDelComment.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wDelComment, reqDelComment)
	if wDelComment.Code != http.StatusOK {
		t.Fatalf("DELETE comment failed with %d: %s", wDelComment.Code, wDelComment.Body.String())
	}

	// 7. DELETE /api/reviews/:id
	wDel := httptest.NewRecorder()
	reqDel, _ := http.NewRequest(http.MethodDelete, "/api/reviews/"+reviewID, nil)
	reqDel.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("DELETE review failed with %d: %s", wDel.Code, wDel.Body.String())
	}

	// 8. POST /api/reviews/fetch-metadata
	// 8a. No auth -> 401
	wMetaNoAuth := httptest.NewRecorder()
	reqMetaNoAuth, _ := http.NewRequest(http.MethodPost, "/api/reviews/fetch-metadata", bytes.NewBufferString(`{"url":"https://example.com"}`))
	reqMetaNoAuth.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(wMetaNoAuth, reqMetaNoAuth)
	if wMetaNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for fetch-metadata without auth, got %d", wMetaNoAuth.Code)
	}

	// 8b. Empty URL -> 400
	wMetaEmpty := httptest.NewRecorder()
	reqMetaEmpty, _ := http.NewRequest(http.MethodPost, "/api/reviews/fetch-metadata", bytes.NewBufferString(`{"url":""}`))
	reqMetaEmpty.Header.Set("Content-Type", "application/json")
	reqMetaEmpty.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wMetaEmpty, reqMetaEmpty)
	if wMetaEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty URL, got %d", wMetaEmpty.Code)
	}

	// 8c. SSRF URL (blocked) -> 422
	wMetaSSRF := httptest.NewRecorder()
	reqMetaSSRF, _ := http.NewRequest(http.MethodPost, "/api/reviews/fetch-metadata", bytes.NewBufferString(`{"url":"http://127.0.0.1:8080/secret"}`))
	reqMetaSSRF.Header.Set("Content-Type", "application/json")
	reqMetaSSRF.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(wMetaSSRF, reqMetaSSRF)
	if wMetaSSRF.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for SSRF URL, got %d", wMetaSSRF.Code)
	}
}
