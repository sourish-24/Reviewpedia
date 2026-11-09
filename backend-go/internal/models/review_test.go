package models_test

import (
	"encoding/json"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/models"
)

func TestReviewJSONSerialization(t *testing.T) {
	oid := bson.NewObjectID()
	userOID := bson.NewObjectID()

	r := models.Review{
		ID: oid,
		Product: models.ProductInfo{
			Name:         "Sony WH-1000XM5",
			Brand:        "Sony",
			Category:     "Electronics",
			PurchaseLink: "https://amazon.com/dp/xyz",
			PurchaseType: "online",
			PurchaseMeta: models.PurchaseMeta{
				Title:       "Sony Headphones",
				Description: "Noise Cancelling",
				Image:       "https://img.com/sony.jpg",
				SiteName:    "Amazon",
				URL:         "https://amazon.com/dp/xyz",
			},
		},
		ReviewContent: models.ReviewContent{
			Title:  "Best ANC headphones",
			Text:   "Super comfortable and great sound quality.",
			Rating: 4.5,
			Media: []models.MediaItem{
				{Type: "image", URL: "https://res.cloudinary.com/test/image/upload/reviewpedia/sample.jpg", Size: 1024},
			},
		},
		User: models.ReviewUser{
			ID:         userOID.Hex(),
			Name:       "testuser",
			ProfilePic: "https://res.cloudinary.com/test/pic.jpg",
		},
		Source: models.ReviewSource{
			Platform:  "Reviewpedia",
			IsScraped: false,
		},
		Location: models.ReviewLocation{
			City:    "New Delhi",
			Lat:     28.7041,
			Lng:     77.1025,
			H3Index: "893da18c333ffff",
		},
		Metadata: models.ReviewMetadata{
			Date: "2026-11-09",
		},
		Analytics: models.ReviewAnalytics{
			SentimentScore: 0.9,
			TrustScore:     88,
			DemandSignals:  12,
		},
		Likes:         []string{"user1", "user2"},
		CommentsCount: 3,
		CreatedAt:     time.Now().UTC(),
		UpdatedAt:     time.Now().UTC(),
	}

	data, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("failed to marshal review: %v", err)
	}

	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	// Verify both "id" and "_id" are present
	if m["id"] != oid.Hex() {
		t.Errorf("expected id %s, got %v", oid.Hex(), m["id"])
	}
	if m["_id"] != oid.Hex() {
		t.Errorf("expected _id %s, got %v", oid.Hex(), m["_id"])
	}

	// Verify product, review, user, location, analytics, likes, commentsCount
	prod, ok := m["product"].(map[string]interface{})
	if !ok || prod["name"] != "Sony WH-1000XM5" {
		t.Errorf("invalid product: %v", m["product"])
	}

	rev, ok := m["review"].(map[string]interface{})
	if !ok || rev["rating"] != 4.5 {
		t.Errorf("invalid review content: %v", m["review"])
	}

	user, ok := m["user"].(map[string]interface{})
	if !ok || user["name"] != "testuser" || user["profilePic"] != "https://res.cloudinary.com/test/pic.jpg" {
		t.Errorf("invalid user: %v", m["user"])
	}

	if count, ok := m["commentsCount"].(float64); !ok || int(count) != 3 {
		t.Errorf("expected commentsCount 3, got %v", m["commentsCount"])
	}

	// Unmarshal back into models.Review
	var deserialized models.Review
	if err := json.Unmarshal(data, &deserialized); err != nil {
		t.Fatalf("failed to unmarshal into Review struct: %v", err)
	}
	if deserialized.ID != oid {
		t.Errorf("expected ObjectID %s, got %s", oid.Hex(), deserialized.ID.Hex())
	}
	if deserialized.Product.Name != "Sony WH-1000XM5" {
		t.Errorf("expected product name 'Sony WH-1000XM5', got %s", deserialized.Product.Name)
	}
}

func TestReviewUser_BSONDecode_ObjectID(t *testing.T) {
	userOID := bson.NewObjectID()
	bsonDoc := bson.M{
		"id":         userOID,
		"name":       "MongooseUser",
		"profilePic": "https://img.com/pic.png",
	}
	rawBytes, err := bson.Marshal(bsonDoc)
	if err != nil {
		t.Fatalf("failed to marshal raw BSON: %v", err)
	}

	var user models.ReviewUser
	if err := bson.Unmarshal(rawBytes, &user); err != nil {
		t.Fatalf("failed to unmarshal BSON into ReviewUser: %v", err)
	}

	if user.ID != userOID.Hex() {
		t.Fatalf("expected user.ID %s, got %s", userOID.Hex(), user.ID)
	}
	if user.Name != "MongooseUser" {
		t.Fatalf("expected name MongooseUser, got %s", user.Name)
	}

	// Test full Review decode with Mongoose user.id ObjectId
	fullReviewBSON := bson.M{
		"_id": bson.NewObjectID(),
		"product": bson.M{
			"name": "Legacy Phone",
		},
		"review": bson.M{
			"rating": 4.0,
		},
		"user": bsonDoc,
	}
	revBytes, err := bson.Marshal(fullReviewBSON)
	if err != nil {
		t.Fatalf("failed to marshal full review BSON: %v", err)
	}

	var rev models.Review
	if err := bson.Unmarshal(revBytes, &rev); err != nil {
		t.Fatalf("failed to unmarshal legacy BSON review: %v", err)
	}
	if rev.User.ID != userOID.Hex() {
		t.Fatalf("expected rev.User.ID %s, got %s", userOID.Hex(), rev.User.ID)
	}
}
