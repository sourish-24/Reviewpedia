package models_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"reviewpedia-backend/internal/models"
)

func TestUserModel_JSONSerialization(t *testing.T) {
	oid := bson.NewObjectID()
	now := time.Now().Truncate(time.Millisecond)

	u := models.User{
		ID:              oid,
		Username:        "testuser",
		Email:           "test@example.com",
		Password:        "hashed-secret-pw",
		Role:            models.RoleUser,
		ProfilePic:      "https://example.com/pic.jpg",
		TotalMediaBytes: 2048,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	data, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("failed to marshal User: %v", err)
	}

	jsonStr := string(data)

	// Password must never be serialized
	if strings.Contains(jsonStr, "hashed-secret-pw") {
		t.Fatalf("password leaked into JSON output: %s", jsonStr)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	// Verify both "id" and "_id" are present
	if parsed["id"] != oid.Hex() {
		t.Errorf("expected id=%s, got %v", oid.Hex(), parsed["id"])
	}
	if parsed["_id"] != oid.Hex() {
		t.Errorf("expected _id=%s, got %v", oid.Hex(), parsed["_id"])
	}
	if parsed["username"] != "testuser" {
		t.Errorf("expected username=testuser, got %v", parsed["username"])
	}
	if parsed["role"] != "user" {
		t.Errorf("expected role=user, got %v", parsed["role"])
	}
}

func TestUserModel_JSONDeserialization(t *testing.T) {
	jsonPayload := `{"id":"507f191e810c19729de860ea","username":"bob","email":"bob@example.com","role":"admin"}`

	var u models.User
	if err := json.Unmarshal([]byte(jsonPayload), &u); err != nil {
		t.Fatalf("failed to unmarshal user: %v", err)
	}

	if u.ID.Hex() != "507f191e810c19729de860ea" {
		t.Errorf("expected ID hex 507f191e810c19729de860ea, got %s", u.ID.Hex())
	}
	if u.Username != "bob" {
		t.Errorf("expected username bob, got %s", u.Username)
	}
	if u.Role != models.RoleAdmin {
		t.Errorf("expected role admin, got %s", u.Role)
	}
}
