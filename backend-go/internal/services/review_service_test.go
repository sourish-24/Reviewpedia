package services_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func setupTestReviewService(t *testing.T) (*services.ReviewService, *services.MediaService, *services.AuthService, func()) {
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

	testDBName := "reviewpedia_test_reviews_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	// Mock Cloudinary HTTP server
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1_1/testcloud/image/upload" || r.URL.Path == "/v1_1/testcloud/video/upload" {
			_, _ = w.Write([]byte(`{
				"secure_url": "https://res.cloudinary.com/testcloud/image/upload/reviewpedia/mock_test.jpg",
				"bytes": 5000,
				"resource_type": "image",
				"public_id": "reviewpedia/mock_test"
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
		JWTSecret: "test-secret-key",
	}
	authSvc := services.NewAuthService(db, cfg, services.NewMockEmailService())
	reviewSvc := services.NewReviewService(db, mediaSvc)

	cleanup := func() {
		mockCloudinary.Close()
		_ = db.Drop(context.Background())
	}

	return reviewSvc, mediaSvc, authSvc, cleanup
}

func TestReviewService_CreateAndGet(t *testing.T) {
	reviewSvc, _, _, cleanup := setupTestReviewService(t)
	defer cleanup()
	ctx := context.Background()

	// Create user
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "review_author",
		Email:           "author@example.com",
		Role:            models.RoleUser,
		ProfilePic:      "https://example.com/author.png",
		TotalMediaBytes: 0,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
	}
	_, err := reviewSvc.UsersCollection().InsertOne(ctx, user)
	if err != nil {
		t.Fatalf("failed to insert test user: %v", err)
	}

	input := services.CreateReviewInput{
		Product: models.ProductInfo{
			Name:         "MacBook Pro M3",
			Brand:        "Apple",
			Category:     "Laptops",
			PurchaseLink: "https://apple.com",
			PurchaseType: "online",
		},
		ReviewContent: models.ReviewContent{
			Text:   "Incredible performance and battery life.",
			Rating: 5.0,
		},
		Location: models.ReviewLocation{
			City: "Cupertino",
			Lat:  37.3346,
			Lng:  -122.0090,
		},
	}

	files := []services.UploadedFile{
		{
			Filename:    "macbook.jpg",
			ContentType: "image/jpeg",
			Data:        []byte("fake macbook image bytes"),
			Size:        5000,
		},
	}

	created, err := reviewSvc.CreateReview(ctx, input, files, user.ID.Hex(), user.Username)
	if err != nil {
		t.Fatalf("CreateReview failed: %v", err)
	}

	if created.ID.IsZero() {
		t.Fatal("expected created review to have non-zero ObjectID")
	}
	if created.Location.H3Index == "" {
		t.Fatal("expected H3Index to be populated")
	}
	if len(created.ReviewContent.Media) != 1 {
		t.Fatalf("expected 1 media item, got %d", len(created.ReviewContent.Media))
	}
	if created.User.ProfilePic != "https://example.com/author.png" {
		t.Errorf("expected author profilePic to be resolved, got %s", created.User.ProfilePic)
	}

	// Verify User totalMediaBytes incremented
	var updatedUser models.User
	err = reviewSvc.UsersCollection().FindOne(ctx, bson.M{"_id": user.ID}).Decode(&updatedUser)
	if err != nil {
		t.Fatalf("failed to fetch updated user: %v", err)
	}
	if updatedUser.TotalMediaBytes != 5000 {
		t.Errorf("expected user TotalMediaBytes = 5000, got %d", updatedUser.TotalMediaBytes)
	}

	// Fetch review by ID
	fetched, err := reviewSvc.GetReviewByID(ctx, created.ID.Hex())
	if err != nil {
		t.Fatalf("GetReviewByID failed: %v", err)
	}
	if fetched.Product.Name != "MacBook Pro M3" {
		t.Errorf("expected product name 'MacBook Pro M3', got %s", fetched.Product.Name)
	}

	// Fetch all reviews (must return a slice)
	allReviews, err := reviewSvc.GetReviews(ctx, "", "")
	if err != nil {
		t.Fatalf("GetReviews failed: %v", err)
	}
	if len(allReviews) != 1 {
		t.Fatalf("expected 1 review, got %d", len(allReviews))
	}

	// Fetch dedicated "My Reviews"
	myReviews, err := reviewSvc.GetMyReviews(ctx, user.ID.Hex(), user.Username)
	if err != nil {
		t.Fatalf("GetMyReviews failed: %v", err)
	}
	if len(myReviews) != 1 {
		t.Fatalf("expected 1 review for my reviews, got %d", len(myReviews))
	}

	// My reviews for another user should be empty
	otherMyReviews, err := reviewSvc.GetMyReviews(ctx, bson.NewObjectID().Hex(), "stranger")
	if err != nil {
		t.Fatalf("GetMyReviews for stranger failed: %v", err)
	}
	if len(otherMyReviews) != 0 {
		t.Fatalf("expected 0 reviews for stranger, got %d", len(otherMyReviews))
	}
}

func TestReviewService_QuotaEnforcement(t *testing.T) {
	reviewSvc, _, _, cleanup := setupTestReviewService(t)
	defer cleanup()
	ctx := context.Background()

	// Create user already at 127 MB usage
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "heavy_user",
		Email:           "heavy@example.com",
		Role:            models.RoleUser,
		TotalMediaBytes: 127 * 1024 * 1024,
	}
	_, _ = reviewSvc.UsersCollection().InsertOne(ctx, user)

	input := services.CreateReviewInput{
		Product: models.ProductInfo{Name: "Item"},
		ReviewContent: models.ReviewContent{Rating: 4.0},
	}
	// Try uploading 2 MB (which pushes past 128 MB limit)
	files := []services.UploadedFile{
		{
			Filename: "big.jpg",
			ContentType: "image/jpeg",
			Data: []byte("big image"),
			Size: 2 * 1024 * 1024,
		},
	}

	_, err := reviewSvc.CreateReview(ctx, input, files, user.ID.Hex(), user.Username)
	if err == nil {
		t.Fatal("expected quota exceeded error, got nil")
	}
}

func TestReviewService_LikeToggle(t *testing.T) {
	reviewSvc, _, _, cleanup := setupTestReviewService(t)
	defer cleanup()
	ctx := context.Background()

	rev := &models.Review{
		ID: bson.NewObjectID(),
		Product: models.ProductInfo{Name: "Pixel 9"},
		ReviewContent: models.ReviewContent{Rating: 5},
		Likes: []string{},
	}
	_, err := reviewSvc.ReviewsCollection().InsertOne(ctx, rev)
	if err != nil {
		t.Fatalf("failed to insert review: %v", err)
	}

	// 1. Toggle like (add)
	res1, err := reviewSvc.ToggleLikeReview(ctx, rev.ID.Hex(), "user123")
	if err != nil {
		t.Fatalf("ToggleLikeReview failed: %v", err)
	}
	if !res1.IsLiked || res1.LikesCount != 1 {
		t.Fatalf("expected isLiked=true, count=1, got %+v", res1)
	}

	// 2. Toggle like again (remove)
	res2, err := reviewSvc.ToggleLikeReview(ctx, rev.ID.Hex(), "user123")
	if err != nil {
		t.Fatalf("ToggleLikeReview failed: %v", err)
	}
	if res2.IsLiked || res2.LikesCount != 0 {
		t.Fatalf("expected isLiked=false, count=0, got %+v", res2)
	}
}

func TestReviewService_CommentsRecursiveDeletion(t *testing.T) {
	reviewSvc, _, _, cleanup := setupTestReviewService(t)
	defer cleanup()
	ctx := context.Background()

	// Insert review
	rev := &models.Review{
		ID: bson.NewObjectID(),
		Product: models.ProductInfo{Name: "Test Product"},
		ReviewContent: models.ReviewContent{Rating: 4},
	}
	_, _ = reviewSvc.ReviewsCollection().InsertOne(ctx, rev)

	// User
	user := &models.User{
		ID:         bson.NewObjectID(),
		Username:   "commenter",
		Email:      "c@example.com",
		ProfilePic: "https://example.com/c.png",
	}
	_, _ = reviewSvc.UsersCollection().InsertOne(ctx, user)

	// Add root comment
	c1, err := reviewSvc.AddComment(ctx, rev.ID.Hex(), services.AddCommentInput{
		Text: "Root comment 1",
	}, user.ID.Hex(), user.Username, user.ProfilePic)
	if err != nil {
		t.Fatalf("AddComment root failed: %v", err)
	}

	// Add nested reply to c1
	c2, err := reviewSvc.AddComment(ctx, rev.ID.Hex(), services.AddCommentInput{
		Text:     "Child reply to c1",
		ParentID: c1.ID.Hex(),
	}, user.ID.Hex(), user.Username, user.ProfilePic)
	if err != nil {
		t.Fatalf("AddComment child failed: %v", err)
	}

	// Add deeply nested reply to c2 (grandchild of c1)
	c3, err := reviewSvc.AddComment(ctx, rev.ID.Hex(), services.AddCommentInput{
		Text:     "Grandchild reply to c2",
		ParentID: c2.ID.Hex(),
	}, user.ID.Hex(), user.Username, user.ProfilePic)
	if err != nil {
		t.Fatalf("AddComment grandchild failed: %v", err)
	}

	// Add another sibling root comment c4
	_, err = reviewSvc.AddComment(ctx, rev.ID.Hex(), services.AddCommentInput{
		Text: "Root comment 2 (sibling)",
	}, user.ID.Hex(), user.Username, user.ProfilePic)
	if err != nil {
		t.Fatalf("AddComment sibling failed: %v", err)
	}

	// Verify total comments = 4
	comments, err := reviewSvc.GetComments(ctx, rev.ID.Hex())
	if err != nil {
		t.Fatalf("GetComments failed: %v", err)
	}
	if len(comments) != 4 {
		t.Fatalf("expected 4 comments, got %d", len(comments))
	}

	// Delete root comment c1 -> MUST recursively delete c1, c2, and c3 in bulk!
	err = reviewSvc.DeleteComment(ctx, rev.ID.Hex(), c1.ID.Hex(), user.ID.Hex(), user.Username, false)
	if err != nil {
		t.Fatalf("DeleteComment failed: %v", err)
	}

	// Check remaining comments: should ONLY be c4 (count = 1)
	remaining, err := reviewSvc.GetComments(ctx, rev.ID.Hex())
	if err != nil {
		t.Fatalf("GetComments after delete failed: %v", err)
	}
	if len(remaining) != 1 {
		t.Fatalf("expected 1 remaining comment, got %d", len(remaining))
	}
	if remaining[0].Text != "Root comment 2 (sibling)" {
		t.Errorf("expected sibling comment to remain, got %s", remaining[0].Text)
	}

	_ = c3 // used in hierarchy

	// Verify cycle guard handles corrupted circular comments without infinite looping
	cycleAOID := bson.NewObjectID()
	cycleBOID := bson.NewObjectID()
	cycleCOID := bson.NewObjectID()

	// A -> B -> C -> A (cycle)
	_, _ = reviewSvc.CommentsCollection().InsertOne(ctx, models.Comment{
		ID:       cycleAOID,
		ReviewID: rev.ID,
		Text:     "Cycle comment A",
		User: models.CommentUser{
			ID:   user.ID.Hex(),
			Name: user.Username,
		},
		ParentID: &cycleCOID, // corrupted: points back to C
	})
	_, _ = reviewSvc.CommentsCollection().InsertOne(ctx, models.Comment{
		ID:       cycleBOID,
		ReviewID: rev.ID,
		Text:     "Cycle comment B",
		User: models.CommentUser{
			ID:   user.ID.Hex(),
			Name: user.Username,
		},
		ParentID: &cycleAOID,
	})
	_, _ = reviewSvc.CommentsCollection().InsertOne(ctx, models.Comment{
		ID:       cycleCOID,
		ReviewID: rev.ID,
		Text:     "Cycle comment C",
		User: models.CommentUser{
			ID:   user.ID.Hex(),
			Name: user.Username,
		},
		ParentID: &cycleBOID,
	})

	err = reviewSvc.DeleteComment(ctx, rev.ID.Hex(), cycleAOID.Hex(), user.ID.Hex(), user.Username, false)
	if err != nil {
		t.Fatalf("DeleteComment with cyclic comments failed: %v", err)
	}
}

func TestReviewService_UpdateAndDeleteReview(t *testing.T) {
	reviewSvc, _, _, cleanup := setupTestReviewService(t)
	defer cleanup()
	ctx := context.Background()

	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "updater",
		Email:           "updater@example.com",
		TotalMediaBytes: 1000,
	}
	_, _ = reviewSvc.UsersCollection().InsertOne(ctx, user)

	// Create review
	rev, err := reviewSvc.CreateReview(ctx, services.CreateReviewInput{
		Product: models.ProductInfo{
			Name:     "Old Product",
			Category: "Books",
		},
		ReviewContent: models.ReviewContent{
			Text:   "Old review text",
			Rating: 3.0,
		},
	}, nil, user.ID.Hex(), user.Username)
	if err != nil {
		t.Fatalf("CreateReview failed: %v", err)
	}

	// Update review
	newName := "Updated Product"
	newText := "Updated review text with more details"
	updated, err := reviewSvc.UpdateReview(ctx, rev.ID.Hex(), services.UpdateReviewInput{
		Product: &models.ProductInfo{
			Name: newName,
		},
		ReviewContent: &models.ReviewContent{
			Text:   newText,
			Rating: 4.5,
		},
	}, nil, user.ID.Hex(), user.Username, false)
	if err != nil {
		t.Fatalf("UpdateReview failed: %v", err)
	}
	if updated.Product.Name != newName {
		t.Errorf("expected product name %s, got %s", newName, updated.Product.Name)
	}
	if updated.ReviewContent.Rating != 4.5 {
		t.Errorf("expected rating 4.5, got %v", updated.ReviewContent.Rating)
	}

	// Update Purchase Info
	meta := &models.PurchaseMeta{
		Title:    "Official Store",
		SiteName: "Bookstore",
		URL:      "https://bookstore.com",
	}
	pLink := "https://bookstore.com"
	withPurchase, err := reviewSvc.UpdatePurchaseInfo(ctx, rev.ID.Hex(), services.PurchaseInfoInput{
		PurchaseLink: &pLink,
		PurchaseType: "online",
		PurchaseMeta: meta,
	}, user.ID.Hex(), user.Username, false)
	if err != nil {
		t.Fatalf("UpdatePurchaseInfo failed: %v", err)
	}
	if withPurchase.Product.PurchaseMeta.SiteName != "Bookstore" {
		t.Errorf("expected SiteName 'Bookstore', got %s", withPurchase.Product.PurchaseMeta.SiteName)
	}
	if withPurchase.Product.PurchaseLink != "https://bookstore.com" {
		t.Errorf("expected PurchaseLink 'https://bookstore.com', got %s", withPurchase.Product.PurchaseLink)
	}

	// Test clearing PurchaseLink with empty string
	emptyLink := ""
	clearedPurchase, err := reviewSvc.UpdatePurchaseInfo(ctx, rev.ID.Hex(), services.PurchaseInfoInput{
		PurchaseLink: &emptyLink,
	}, user.ID.Hex(), user.Username, false)
	if err != nil {
		t.Fatalf("UpdatePurchaseInfo clear failed: %v", err)
	}
	if clearedPurchase.Product.PurchaseLink != "" {
		t.Errorf("expected PurchaseLink to be cleared to empty string, got %s", clearedPurchase.Product.PurchaseLink)
	}

	// Unauthorized delete attempt by another user
	err = reviewSvc.DeleteReview(ctx, rev.ID.Hex(), bson.NewObjectID().Hex(), "random_user", false)
	if !errors.Is(err, services.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}

	// Authorized delete
	err = reviewSvc.DeleteReview(ctx, rev.ID.Hex(), user.ID.Hex(), user.Username, false)
	if err != nil {
		t.Fatalf("DeleteReview failed: %v", err)
	}

	// Verify not found
	_, err = reviewSvc.GetReviewByID(ctx, rev.ID.Hex())
	if !errors.Is(err, services.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after deletion, got %v", err)
	}
}

func TestReviewService_ToggleLikeComment(t *testing.T) {
	reviewSvc, _, _, cleanup := setupTestReviewService(t)
	defer cleanup()
	ctx := context.Background()

	rev := &models.Review{
		ID:            bson.NewObjectID(),
		Product:       models.ProductInfo{Name: "Item"},
		ReviewContent: models.ReviewContent{Rating: 4},
	}
	_, _ = reviewSvc.ReviewsCollection().InsertOne(ctx, rev)

	comment, err := reviewSvc.AddComment(ctx, rev.ID.Hex(), services.AddCommentInput{
		Text: "Nice product",
	}, "user1", "alice", "")
	if err != nil {
		t.Fatalf("AddComment failed: %v", err)
	}

	// Like comment
	res1, err := reviewSvc.ToggleLikeComment(ctx, comment.ID.Hex(), "liker1")
	if err != nil {
		t.Fatalf("ToggleLikeComment failed: %v", err)
	}
	if !res1.IsLiked || res1.LikesCount != 1 {
		t.Fatalf("expected isLiked=true, count=1, got %+v", res1)
	}

	// Unlike comment
	res2, err := reviewSvc.ToggleLikeComment(ctx, comment.ID.Hex(), "liker1")
	if err != nil {
		t.Fatalf("ToggleLikeComment unlike failed: %v", err)
	}
	if res2.IsLiked || res2.LikesCount != 0 {
		t.Fatalf("expected isLiked=false, count=0, got %+v", res2)
	}
}

func TestReviewService_UpdateReview_QuotaFailureDoesNotDeleteOldMedia(t *testing.T) {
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

	testDBName := "reviewpedia_test_quota_fail_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}
	defer func() { _ = db.Drop(context.Background()) }()

	var destroyCallCount int32
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/destroy") {
			atomic.AddInt32(&destroyCallCount, 1)
			_, _ = w.Write([]byte(`{"result": "ok"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockCloudinary.Close()

	mediaSvc := services.NewMediaService("testcloud", "testkey", "testsecret")
	mediaSvc.SetBaseURL(mockCloudinary.URL + "/v1_1/testcloud")

	reviewSvc := services.NewReviewService(db, mediaSvc)

	// Create user already at 127 MB
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "quota_edge_user",
		TotalMediaBytes: 127 * 1024 * 1024,
	}
	_, _ = reviewSvc.UsersCollection().InsertOne(ctx, user)

	// Review with existing media
	rev := &models.Review{
		ID: bson.NewObjectID(),
		Product: models.ProductInfo{
			Name: "Product",
		},
		ReviewContent: models.ReviewContent{
			Rating: 5,
			Media: []models.MediaItem{
				{
					Type: "image",
					URL:  "https://res.cloudinary.com/testcloud/image/upload/reviewpedia/existing.jpg",
					Size: 500,
				},
			},
		},
		User: models.ReviewUser{
			ID:   user.ID.Hex(),
			Name: user.Username,
		},
	}
	_, _ = reviewSvc.ReviewsCollection().InsertOne(ctx, rev)

	// Try UpdateReview without keeping existing media (so it would be removed)
	// and providing new files of 3 MB (which pushes past 128 MB quota)
	newFiles := []services.UploadedFile{
		{
			Filename:    "toobig.jpg",
			ContentType: "image/jpeg",
			Data:        []byte("large"),
			Size:        3 * 1024 * 1024,
		},
	}

	_, err = reviewSvc.UpdateReview(ctx, rev.ID.Hex(), services.UpdateReviewInput{
		ExistingMedia: []models.MediaItem{}, // removes old media
	}, newFiles, user.ID.Hex(), user.Username, false)

	if err == nil {
		t.Fatal("expected quota exceeded error, got nil")
	}

	// Give a moment for any premature goroutines
	time.Sleep(100 * time.Millisecond)

	// Verify Cloudinary destroy was NEVER called because quota check failed first!
	if atomic.LoadInt32(&destroyCallCount) != 0 {
		t.Fatalf("expected 0 Cloudinary destroy calls on quota failure, got %d", atomic.LoadInt32(&destroyCallCount))
	}
}

func TestReviewService_CreateReview_UploadFailureDoesNotConsumeQuota(t *testing.T) {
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

	testDBName := "reviewpedia_test_upload_fail_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}
	defer func() { _ = db.Drop(context.Background()) }()

	// Mock server that returns 500 on upload
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Cloudinary simulated 500 server error", http.StatusInternalServerError)
	}))
	defer mockCloudinary.Close()

	mediaSvc := services.NewMediaService("testcloud", "testkey", "testsecret")
	mediaSvc.SetBaseURL(mockCloudinary.URL + "/v1_1/testcloud")

	reviewSvc := services.NewReviewService(db, mediaSvc)

	initialBytes := int64(2048)
	user := &models.User{
		ID:              bson.NewObjectID(),
		Username:        "test_fail_user",
		TotalMediaBytes: initialBytes,
	}
	_, _ = reviewSvc.UsersCollection().InsertOne(ctx, user)

	files := []services.UploadedFile{
		{
			Filename:    "test.jpg",
			ContentType: "image/jpeg",
			Data:        []byte("data"),
			Size:        10000,
		},
	}

	_, err = reviewSvc.CreateReview(ctx, services.CreateReviewInput{
		Product: models.ProductInfo{Name: "FailItem"},
		ReviewContent: models.ReviewContent{Rating: 4},
	}, files, user.ID.Hex(), user.Username)

	if err == nil {
		t.Fatal("expected upload error, got nil")
	}

	// Verify user's totalMediaBytes was NOT incremented!
	var refreshedUser models.User
	err = reviewSvc.UsersCollection().FindOne(ctx, bson.M{"_id": user.ID}).Decode(&refreshedUser)
	if err != nil {
		t.Fatalf("failed to fetch user: %v", err)
	}

	if refreshedUser.TotalMediaBytes != initialBytes {
		t.Fatalf("expected user storage to remain %d, but was modified to %d", initialBytes, refreshedUser.TotalMediaBytes)
	}
}
