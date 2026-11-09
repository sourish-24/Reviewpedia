package models_test

import (
	"encoding/json"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/models"
)

func TestSnippetJSONSerialization(t *testing.T) {
	oid := bson.NewObjectID()
	commentOID := bson.NewObjectID()
	parentOID := bson.NewObjectID().Hex()

	s := models.Snippet{
		ID:           oid,
		VideoURL:     "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/snippet_test.mp4",
		ThumbnailURL: "https://res.cloudinary.com/testcloud/video/upload/reviewpedia/snippet_test.jpg",
		Duration:     45.2,
		VideoSize:    1048576,
		Product: models.SnippetProduct{
			Name:         "Keychron Q1 Pro",
			Brand:        "Keychron",
			Category:     "Keyboards",
			Rating:       4.8,
			PurchaseLink: "https://keychron.com/q1-pro",
		},
		Caption: "Incredible custom mechanical keyboard with wireless support!",
		User: models.SnippetUser{
			ID:         bson.NewObjectID().Hex(),
			Name:       "mechanical_geek",
			ProfilePic: "https://res.cloudinary.com/testcloud/avatar.jpg",
		},
		Likes: []string{"user1", "user2"},
		Views: 120,
		Comments: []models.SnippetComment{
			{
				ID: commentOID,
				User: models.SnippetUser{
					ID:         "commenter1",
					Name:       "alice",
					ProfilePic: "https://res.cloudinary.com/testcloud/alice.jpg",
				},
				Text:      "Great sound profile!",
				ParentID:  &parentOID,
				Likes:     []string{"user1"},
				CreatedAt: time.Now(),
			},
		},
		CreatedAt:     time.Now().Add(-1 * time.Hour),
		UpdatedAt:     time.Now(),
		LikesCount:    2,
		IsLiked:       true,
		CommentsCount: 1,
	}

	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("failed to marshal Snippet: %v", err)
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("failed to unmarshal JSON into map: %v", err)
	}

	// Verify dual "id" and "_id"
	if raw["id"] != oid.Hex() {
		t.Errorf("expected id '%s', got '%v'", oid.Hex(), raw["id"])
	}
	if raw["_id"] != oid.Hex() {
		t.Errorf("expected _id '%s', got '%v'", oid.Hex(), raw["_id"])
	}

	// Verify computed fields
	if raw["likesCount"] != float64(2) {
		t.Errorf("expected likesCount 2, got %v", raw["likesCount"])
	}
	if raw["isLiked"] != true {
		t.Errorf("expected isLiked true, got %v", raw["isLiked"])
	}
	if raw["commentsCount"] != float64(1) {
		t.Errorf("expected commentsCount 1, got %v", raw["commentsCount"])
	}

	// Verify embedded comment
	comments, ok := raw["comments"].([]interface{})
	if !ok || len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %v", raw["comments"])
	}
	commMap := comments[0].(map[string]interface{})
	if commMap["id"] != commentOID.Hex() {
		t.Errorf("expected comment id '%s', got '%v'", commentOID.Hex(), commMap["id"])
	}
	if commMap["_id"] != commentOID.Hex() {
		t.Errorf("expected comment _id '%s', got '%v'", commentOID.Hex(), commMap["_id"])
	}
	if commMap["parentId"] != parentOID {
		t.Errorf("expected comment parentId '%s', got '%v'", parentOID, commMap["parentId"])
	}
}

func TestSnippetUserBSONDecoding(t *testing.T) {
	t.Run("Decodes BSON ObjectID as hex string", func(t *testing.T) {
		oid := bson.NewObjectID()
		doc := bson.D{
			{Key: "id", Value: oid},
			{Key: "name", Value: "testuser"},
			{Key: "profilePic", Value: "pic.jpg"},
		}

		bytes, err := bson.Marshal(doc)
		if err != nil {
			t.Fatalf("failed to marshal bson.D: %v", err)
		}

		var u models.SnippetUser
		if err := bson.Unmarshal(bytes, &u); err != nil {
			t.Fatalf("failed to unmarshal SnippetUser: %v", err)
		}

		if u.ID != oid.Hex() {
			t.Errorf("expected ID '%s', got '%s'", oid.Hex(), u.ID)
		}
		if u.Name != "testuser" {
			t.Errorf("expected Name 'testuser', got '%s'", u.Name)
		}
		if u.ProfilePic != "pic.jpg" {
			t.Errorf("expected ProfilePic 'pic.jpg', got '%s'", u.ProfilePic)
		}
	})

	t.Run("Decodes string ID directly", func(t *testing.T) {
		doc := bson.D{
			{Key: "id", Value: "custom_str_id"},
			{Key: "name", Value: "testuser2"},
			{Key: "profilePic", Value: ""},
		}

		bytes, err := bson.Marshal(doc)
		if err != nil {
			t.Fatalf("failed to marshal bson.D: %v", err)
		}

		var u models.SnippetUser
		if err := bson.Unmarshal(bytes, &u); err != nil {
			t.Fatalf("failed to unmarshal SnippetUser: %v", err)
		}

		if u.ID != "custom_str_id" {
			t.Errorf("expected ID 'custom_str_id', got '%s'", u.ID)
		}
	})

	t.Run("Marshals valid hex string back to ObjectID", func(t *testing.T) {
		oid := bson.NewObjectID()
		u := models.SnippetUser{
			ID:         oid.Hex(),
			Name:       "marshaled_user",
			ProfilePic: "pic.png",
		}

		b, err := bson.Marshal(u)
		if err != nil {
			t.Fatalf("failed to marshal SnippetUser: %v", err)
		}

		var raw bson.Raw
		if err := bson.Unmarshal(b, &raw); err != nil {
			t.Fatalf("failed to unmarshal raw: %v", err)
		}

		val, err := raw.LookupErr("id")
		if err != nil {
			t.Fatalf("id field missing in marshaled BSON: %v", err)
		}

		marshaledOID, ok := val.ObjectIDOK()
		if !ok {
			t.Fatalf("expected field 'id' to be BSON ObjectID, got type %v", val.Type)
		}
		if marshaledOID != oid {
			t.Errorf("expected ObjectID '%s', got '%s'", oid.Hex(), marshaledOID.Hex())
		}
	})
}
