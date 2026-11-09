package models_test

import (
	"encoding/json"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/models"
)

func TestCommentJSONSerialization(t *testing.T) {
	commentOID := bson.NewObjectID()
	reviewOID := bson.NewObjectID()
	parentOID := bson.NewObjectID()
	userOID := bson.NewObjectID()

	c := models.Comment{
		ID:       commentOID,
		ReviewID: reviewOID,
		ParentID: &parentOID,
		User: models.CommentUser{
			ID:         userOID.Hex(),
			Name:       "alice",
			ProfilePic: "https://pic.com/alice.jpg",
		},
		Text:      "Great review, loved the battery life details!",
		Likes:     []string{"bob"},
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}

	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("failed to marshal comment: %v", err)
	}

	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	if m["id"] != commentOID.Hex() {
		t.Errorf("expected id %s, got %v", commentOID.Hex(), m["id"])
	}
	if m["_id"] != commentOID.Hex() {
		t.Errorf("expected _id %s, got %v", commentOID.Hex(), m["_id"])
	}
	if m["reviewId"] != reviewOID.Hex() {
		t.Errorf("expected reviewId %s, got %v", reviewOID.Hex(), m["reviewId"])
	}
	if m["parentId"] != parentOID.Hex() {
		t.Errorf("expected parentId %s, got %v", parentOID.Hex(), m["parentId"])
	}
	if m["text"] != "Great review, loved the battery life details!" {
		t.Errorf("expected text match, got %v", m["text"])
	}

	// Unmarshal back
	var deserialized models.Comment
	if err := json.Unmarshal(data, &deserialized); err != nil {
		t.Fatalf("failed to unmarshal into Comment struct: %v", err)
	}
	if deserialized.ID != commentOID {
		t.Errorf("expected ID %s, got %s", commentOID.Hex(), deserialized.ID.Hex())
	}
	if deserialized.ReviewID != reviewOID {
		t.Errorf("expected ReviewID %s, got %s", reviewOID.Hex(), deserialized.ReviewID.Hex())
	}
	if deserialized.ParentID == nil || *deserialized.ParentID != parentOID {
		t.Errorf("expected ParentID %s, got %v", parentOID.Hex(), deserialized.ParentID)
	}
}
