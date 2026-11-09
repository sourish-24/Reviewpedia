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

	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

func setupTestSnippetService(t *testing.T) (*services.SnippetService, *services.MediaService, *int32, func()) {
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

	testDBName := "reviewpedia_test_snippets_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	var deleteCallCount int32

	// Mock Cloudinary HTTP server
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/video/upload") {
			_, _ = w.Write([]byte(`{
				"secure_url": "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/mock_snippet.mp4",
				"bytes": 5242880,
				"resource_type": "video",
				"public_id": "reviewpedia/mock_snippet"
			}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/video/destroy") || strings.HasSuffix(r.URL.Path, "/image/destroy") {
			atomic.AddInt32(&deleteCallCount, 1)
			_, _ = w.Write([]byte(`{"result": "ok"}`))
			return
		}
		http.NotFound(w, r)
	}))

	mediaSvc := services.NewMediaService("testcloud", "mock_key", "mock_secret")
	mediaSvc.SetBaseURL(mockCloudinary.URL + "/v1_1/testcloud")

	snippetSvc := services.NewSnippetService(db, mediaSvc)

	cleanup := func() {
		mockCloudinary.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = db.Drop(cleanCtx)
		_ = db.Client().Disconnect(cleanCtx)
	}

	return snippetSvc, mediaSvc, &deleteCallCount, cleanup
}

func TestSnippetService_CreateSnippet(t *testing.T) {
	svc, _, _, cleanup := setupTestSnippetService(t)
	defer cleanup()

	ctx := context.Background()

	// Seed user
	userOID := bson.NewObjectID()
	seedUser := models.User{
		ID:              userOID,
		Username:        "videocreator",
		Email:           "creator@example.com",
		TotalMediaBytes: 1000,
	}
	_, err := svc.UsersCollection().InsertOne(ctx, seedUser)
	if err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}

	validFile := services.UploadedFile{
		Filename:    "test.mp4",
		ContentType: "video/mp4",
		Data:        []byte("mock-video-bytes-12345"),
		Size:        5242880, // 5 MB
	}

	validInput := services.CreateSnippetInput{
		Product: models.SnippetProduct{
			Name:         "Sony A7 IV",
			Brand:        "Sony",
			Category:     "Cameras",
			Rating:       4.9,
			PurchaseLink: "https://sony.com/a7iv",
		},
		Caption:  "Hands on 60 second review of the A7 IV",
		Duration: 58.5,
	}

	t.Run("Fails if video file is missing", func(t *testing.T) {
		emptyFile := services.UploadedFile{}
		_, err := svc.CreateSnippet(ctx, validInput, emptyFile, userOID.Hex(), "videocreator")
		if !errors.Is(err, services.ErrBadRequest) {
			t.Errorf("expected ErrBadRequest for missing video file, got %v", err)
		}
	})

	t.Run("Fails if product name is empty", func(t *testing.T) {
		invalidInput := validInput
		invalidInput.Product.Name = "   "
		_, err := svc.CreateSnippet(ctx, invalidInput, validFile, userOID.Hex(), "videocreator")
		if !errors.Is(err, services.ErrBadRequest) {
			t.Errorf("expected ErrBadRequest for empty product name, got %v", err)
		}
	})

	t.Run("Fails if rating is out of range", func(t *testing.T) {
		invalidInput := validInput
		invalidInput.Product.Rating = 5.5
		_, err := svc.CreateSnippet(ctx, invalidInput, validFile, userOID.Hex(), "videocreator")
		if !errors.Is(err, services.ErrBadRequest) {
			t.Errorf("expected ErrBadRequest for rating > 5, got %v", err)
		}

		invalidInput.Product.Rating = 0
		_, err = svc.CreateSnippet(ctx, invalidInput, validFile, userOID.Hex(), "videocreator")
		if !errors.Is(err, services.ErrBadRequest) {
			t.Errorf("expected ErrBadRequest for rating < 1, got %v", err)
		}
	})

	t.Run("Fails if duration exceeds 62 seconds limit", func(t *testing.T) {
		invalidInput := validInput
		invalidInput.Duration = 63.0
		_, err := svc.CreateSnippet(ctx, invalidInput, validFile, userOID.Hex(), "videocreator")
		if !errors.Is(err, services.ErrBadRequest) {
			t.Errorf("expected ErrBadRequest for duration > 62s, got %v", err)
		}
	})

	t.Run("Fails if user exceeds 128 MB storage quota", func(t *testing.T) {
		// Set user quota near limit
		_, _ = svc.UsersCollection().UpdateOne(ctx, bson.M{"_id": userOID}, bson.M{"$set": bson.M{"totalMediaBytes": services.MaxMediaLimit - 1000}})
		_, err := svc.CreateSnippet(ctx, validInput, validFile, userOID.Hex(), "videocreator")
		if err == nil || !strings.Contains(err.Error(), "Storage limit reached") {
			t.Errorf("expected quota exceeded error, got %v", err)
		}

		// Reset user quota
		_, _ = svc.UsersCollection().UpdateOne(ctx, bson.M{"_id": userOID}, bson.M{"$set": bson.M{"totalMediaBytes": 1000}})
	})

	t.Run("Successfully creates snippet and increments user totalMediaBytes", func(t *testing.T) {
		snippet, err := svc.CreateSnippet(ctx, validInput, validFile, userOID.Hex(), "videocreator")
		if err != nil {
			t.Fatalf("failed to create snippet: %v", err)
		}

		if snippet.ID.IsZero() {
			t.Errorf("expected non-zero snippet ID")
		}
		if snippet.VideoURL != "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/mock_snippet.mp4" {
			t.Errorf("unexpected VideoURL: %s", snippet.VideoURL)
		}
		if snippet.VideoSize != 5242880 {
			t.Errorf("expected VideoSize 5242880, got %d", snippet.VideoSize)
		}
		if snippet.Duration != 59 { // rounded 58.5 -> 59
			t.Errorf("expected rounded duration 59, got %v", snippet.Duration)
		}
		if snippet.User.ID != userOID.Hex() {
			t.Errorf("expected User.ID '%s', got '%s'", userOID.Hex(), snippet.User.ID)
		}

		// Verify user totalMediaBytes was incremented
		var u models.User
		if err := svc.UsersCollection().FindOne(ctx, bson.M{"_id": userOID}).Decode(&u); err != nil {
			t.Fatalf("failed to query updated user: %v", err)
		}
		expectedBytes := int64(1000 + 5242880)
		if u.TotalMediaBytes != expectedBytes {
			t.Errorf("expected user totalMediaBytes %d, got %d", expectedBytes, u.TotalMediaBytes)
		}
	})
}

func TestSnippetService_DeleteSnippet_QuotaLeakFix(t *testing.T) {
	svc, _, deleteCallCount, cleanup := setupTestSnippetService(t)
	defer cleanup()

	ctx := context.Background()

	userOID := bson.NewObjectID()
	initialBytes := int64(10485760) // 10 MB
	videoSize := int64(5242880)     // 5 MB

	seedUser := models.User{
		ID:              userOID,
		Username:        "author1",
		TotalMediaBytes: initialBytes,
	}
	_, _ = svc.UsersCollection().InsertOne(ctx, seedUser)

	snippetOID := bson.NewObjectID()
	seedSnippet := models.Snippet{
		ID:        snippetOID,
		VideoURL:  "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/mock_snippet.mp4",
		VideoSize: videoSize,
		Product: models.SnippetProduct{
			Name:     "Test Product",
			Category: "Tech",
			Rating:   4.0,
		},
		User: models.SnippetUser{
			ID:   userOID.Hex(),
			Name: "author1",
		},
	}
	_, _ = svc.SnippetsCollection().InsertOne(ctx, seedSnippet)

	t.Run("Non-owner non-admin cannot delete snippet", func(t *testing.T) {
		otherUserOID := bson.NewObjectID().Hex()
		err := svc.DeleteSnippet(ctx, snippetOID.Hex(), otherUserOID, "otheruser", false)
		if !errors.Is(err, services.ErrUnauthorized) {
			t.Errorf("expected ErrUnauthorized, got %v", err)
		}
	})

	t.Run("Owner can delete snippet, triggering quota decrement and Cloudinary cleanup", func(t *testing.T) {
		err := svc.DeleteSnippet(ctx, snippetOID.Hex(), userOID.Hex(), "author1", false)
		if err != nil {
			t.Fatalf("unexpected error deleting snippet: %v", err)
		}

		// Verify snippet deleted
		var s models.Snippet
		err = svc.SnippetsCollection().FindOne(ctx, bson.M{"_id": snippetOID}).Decode(&s)
		if err == nil {
			t.Errorf("expected snippet to be deleted from database")
		}

		// Verify user totalMediaBytes decremented
		var u models.User
		if err := svc.UsersCollection().FindOne(ctx, bson.M{"_id": userOID}).Decode(&u); err != nil {
			t.Fatalf("failed to query user: %v", err)
		}
		expectedBytes := initialBytes - videoSize
		if u.TotalMediaBytes != expectedBytes {
			t.Errorf("expected totalMediaBytes decremented to %d, got %d", expectedBytes, u.TotalMediaBytes)
		}

		// Allow async goroutine to execute
		time.Sleep(100 * time.Millisecond)
		if atomic.LoadInt32(deleteCallCount) == 0 {
			t.Errorf("expected Cloudinary destroy call to be dispatched")
		}
	})
}

func TestSnippetService_AtomicLikesAndViews(t *testing.T) {
	svc, _, _, cleanup := setupTestSnippetService(t)
	defer cleanup()

	ctx := context.Background()

	snippetOID := bson.NewObjectID()
	seedSnippet := models.Snippet{
		ID:        snippetOID,
		VideoURL:  "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/mock_snippet.mp4",
		VideoSize: 1000,
		Product: models.SnippetProduct{
			Name:     "Test Keyboard",
			Category: "Tech",
			Rating:   5.0,
		},
		User: models.SnippetUser{
			ID:   bson.NewObjectID().Hex(),
			Name: "user_a",
		},
		Likes: []string{"user_1"},
		Views: 10,
	}
	_, _ = svc.SnippetsCollection().InsertOne(ctx, seedSnippet)

	t.Run("Atomic ToggleLikeSnippet adds then removes user", func(t *testing.T) {
		// Toggle user_2 -> adds
		res1, err := svc.ToggleLikeSnippet(ctx, snippetOID.Hex(), "user_2")
		if err != nil {
			t.Fatalf("failed to toggle like: %v", err)
		}
		if !res1.IsLiked || res1.LikesCount != 2 {
			t.Errorf("expected IsLiked true and LikesCount 2, got %v and %d", res1.IsLiked, res1.LikesCount)
		}

		// Toggle user_2 again -> removes
		res2, err := svc.ToggleLikeSnippet(ctx, snippetOID.Hex(), "user_2")
		if err != nil {
			t.Fatalf("failed to toggle like: %v", err)
		}
		if res2.IsLiked || res2.LikesCount != 1 {
			t.Errorf("expected IsLiked false and LikesCount 1, got %v and %d", res2.IsLiked, res2.LikesCount)
		}
	})

	t.Run("IncrementView increments views atomically", func(t *testing.T) {
		err := svc.IncrementView(ctx, snippetOID.Hex())
		if err != nil {
			t.Fatalf("failed to increment view: %v", err)
		}

		var s models.Snippet
		_ = svc.SnippetsCollection().FindOne(ctx, bson.M{"_id": snippetOID}).Decode(&s)
		if s.Views != 11 {
			t.Errorf("expected Views 11, got %d", s.Views)
		}
	})
}

func TestSnippetService_EmbeddedComments(t *testing.T) {
	svc, _, _, cleanup := setupTestSnippetService(t)
	defer cleanup()

	ctx := context.Background()

	snippetAuthorOID := bson.NewObjectID()
	commentAuthorOID := bson.NewObjectID()

	_, _ = svc.UsersCollection().InsertOne(ctx, models.User{
		ID:       commentAuthorOID,
		Username: "commenter_bob",
	})
	_, _ = svc.UsersCollection().InsertOne(ctx, models.User{
		ID:       snippetAuthorOID,
		Username: "snippet_alice",
	})

	snippetOID := bson.NewObjectID()
	seedSnippet := models.Snippet{
		ID: snippetOID,
		Product: models.SnippetProduct{
			Name:     "Test Headset",
			Category: "Audio",
			Rating:   4.5,
		},
		User: models.SnippetUser{
			ID:   snippetAuthorOID.Hex(),
			Name: "snippet_alice",
		},
		Comments: []models.SnippetComment{},
	}
	_, _ = svc.SnippetsCollection().InsertOne(ctx, seedSnippet)

	var parentCommentID string
	var replyCommentID string

	t.Run("AddComment adds top-level comment", func(t *testing.T) {
		c, err := svc.AddComment(ctx, snippetOID.Hex(), "Great video!", "", commentAuthorOID.Hex(), "commenter_bob")
		if err != nil {
			t.Fatalf("failed to add comment: %v", err)
		}
		if c.ID.IsZero() {
			t.Errorf("expected non-zero comment ID")
		}
		if c.Text != "Great video!" {
			t.Errorf("expected comment text 'Great video!', got '%s'", c.Text)
		}
		if c.ParentID != nil {
			t.Errorf("expected nil parentID for top comment, got %v", c.ParentID)
		}
		parentCommentID = c.ID.Hex()
	})

	t.Run("AddComment adds nested reply", func(t *testing.T) {
		c, err := svc.AddComment(ctx, snippetOID.Hex(), "Thanks Bob!", parentCommentID, snippetAuthorOID.Hex(), "snippet_alice")
		if err != nil {
			t.Fatalf("failed to add reply: %v", err)
		}
		if c.ParentID == nil || *c.ParentID != parentCommentID {
			t.Errorf("expected ParentID '%s', got %v", parentCommentID, c.ParentID)
		}
		replyCommentID = c.ID.Hex()
	})

	t.Run("ToggleLikeComment toggles likes on embedded comment", func(t *testing.T) {
		res1, err := svc.ToggleLikeComment(ctx, snippetOID.Hex(), parentCommentID, "user_x")
		if err != nil {
			t.Fatalf("failed to like comment: %v", err)
		}
		if !res1.IsLiked || res1.LikesCount != 1 {
			t.Errorf("expected comment liked with count 1, got %v and %d", res1.IsLiked, res1.LikesCount)
		}

		res2, err := svc.ToggleLikeComment(ctx, snippetOID.Hex(), parentCommentID, "user_x")
		if err != nil {
			t.Fatalf("failed to unlike comment: %v", err)
		}
		if res2.IsLiked || res2.LikesCount != 0 {
			t.Errorf("expected comment unliked with count 0, got %v and %d", res2.IsLiked, res2.LikesCount)
		}
	})

	t.Run("DeleteComment cascades deletion to replies", func(t *testing.T) {
		// Deleting parentCommentID should also remove replyCommentID
		remaining, err := svc.DeleteComment(ctx, snippetOID.Hex(), parentCommentID, commentAuthorOID.Hex(), "commenter_bob", false)
		if err != nil {
			t.Fatalf("failed to delete comment: %v", err)
		}
		if len(remaining) != 0 {
			t.Errorf("expected 0 remaining comments after cascading delete, got %d", len(remaining))
		}
		_ = replyCommentID

		// Verify in database
		var s models.Snippet
		_ = svc.SnippetsCollection().FindOne(ctx, bson.M{"_id": snippetOID}).Decode(&s)
		if len(s.Comments) != 0 {
			t.Errorf("expected 0 comments in db, got %d", len(s.Comments))
		}
	})
}

func TestSnippetService_GetSnippets(t *testing.T) {
	svc, _, _, cleanup := setupTestSnippetService(t)
	defer cleanup()

	ctx := context.Background()

	authorOID := bson.NewObjectID()
	seedUser := models.User{
		ID:         authorOID,
		Username:   "latest_username",
		ProfilePic: "https://res.cloudinary.com/testcloud/avatar_new.jpg",
	}
	_, _ = svc.UsersCollection().InsertOne(ctx, seedUser)

	s1 := models.Snippet{
		ID:       bson.NewObjectID(),
		VideoURL: "https://res.cloudinary.com/test/vid1.mp4",
		Product: models.SnippetProduct{
			Name:     "Wireless Mouse",
			Brand:    "Logitech",
			Category: "Computers",
			Rating:   4.5,
		},
		Caption: "Ergonomic wireless mouse review",
		User: models.SnippetUser{
			ID:         authorOID.Hex(),
			Name:       "old_username",
			ProfilePic: "old_pic.jpg",
		},
		Likes:     []string{"user_test_1"},
		CreatedAt: time.Now().Add(-2 * time.Minute),
	}
	s2 := models.Snippet{
		ID:       bson.NewObjectID(),
		VideoURL: "https://res.cloudinary.com/test/vid2.mp4",
		Product: models.SnippetProduct{
			Name:     "Mechanical Keyboard",
			Brand:    "Keychron",
			Category: "Keyboards",
			Rating:   5.0,
		},
		Caption:   "Best typing experience",
		User:      models.SnippetUser{ID: "another_user", Name: "someone"},
		Likes:     []string{},
		CreatedAt: time.Now().Add(-1 * time.Minute),
	}
	_, _ = svc.SnippetsCollection().InsertOne(ctx, s1)
	_, _ = svc.SnippetsCollection().InsertOne(ctx, s2)

	t.Run("Returns flat array with category filtering", func(t *testing.T) {
		snippets, err := svc.GetSnippets(ctx, "Keyboards", "", 0, 50, "")
		if err != nil {
			t.Fatalf("failed to get snippets: %v", err)
		}
		if len(snippets) != 1 {
			t.Fatalf("expected 1 snippet for Keyboards, got %d", len(snippets))
		}
		if snippets[0].Product.Category != "Keyboards" {
			t.Errorf("expected Keyboards, got %s", snippets[0].Product.Category)
		}
	})

	t.Run("Populates latest author profile picture and username", func(t *testing.T) {
		snippets, err := svc.GetSnippets(ctx, "", "", 0, 50, "user_test_1")
		if err != nil {
			t.Fatalf("failed to get snippets: %v", err)
		}
		if len(snippets) < 2 {
			t.Fatalf("expected at least 2 snippets, got %d", len(snippets))
		}

		var target *models.Snippet
		for i := range snippets {
			if snippets[i].ID == s1.ID {
				target = &snippets[i]
				break
			}
		}
		if target == nil {
			t.Fatalf("s1 not found in result")
		}
		if target.User.Name != "latest_username" {
			t.Errorf("expected updated username 'latest_username', got '%s'", target.User.Name)
		}
		if target.User.ProfilePic != "https://res.cloudinary.com/testcloud/avatar_new.jpg" {
			t.Errorf("expected updated profilePic, got '%s'", target.User.ProfilePic)
		}
		if !target.IsLiked {
			t.Errorf("expected IsLiked true for user_test_1")
		}
	})
}
