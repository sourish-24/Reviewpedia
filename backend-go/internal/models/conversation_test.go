package models_test

import (
	"encoding/json"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/models"
)

func TestConversationJSONSerialization(t *testing.T) {
	oid := bson.NewObjectID()
	now := time.Now().Truncate(time.Millisecond)

	conv := models.Conversation{
		ID:            oid.Hex(),
		Participants:  []string{"user_1", "user_2"},
		LastMessage:   "Hello from Go backend!",
		LastMessageAt: now,
		CreatedAt:     now.Add(-2 * time.Hour),
		UpdatedAt:     now,
	}

	data, err := json.Marshal(conv)
	if err != nil {
		t.Fatalf("failed to marshal Conversation: %v", err)
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	// Dual ID test
	if raw["id"] != oid.Hex() {
		t.Errorf("expected id '%s', got '%v'", oid.Hex(), raw["id"])
	}
	if raw["_id"] != oid.Hex() {
		t.Errorf("expected _id '%s', got '%v'", oid.Hex(), raw["_id"])
	}

	if raw["lastMessage"] != "Hello from Go backend!" {
		t.Errorf("expected lastMessage match, got '%v'", raw["lastMessage"])
	}

	parts, ok := raw["participants"].([]interface{})
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 participants, got %v", raw["participants"])
	}
}

func TestConversationBSONDecoding(t *testing.T) {
	t.Run("Decodes BSON with ObjectID _id and ObjectID participants", func(t *testing.T) {
		convOID := bson.NewObjectID()
		p1OID := bson.NewObjectID()
		p2OID := bson.NewObjectID()
		now := time.Now().Truncate(time.Millisecond)

		doc := bson.D{
			{Key: "_id", Value: convOID},
			{Key: "participants", Value: bson.A{p1OID, p2OID}},
			{Key: "lastMessage", Value: "Hey there"},
			{Key: "lastMessageAt", Value: now},
			{Key: "createdAt", Value: now},
			{Key: "updatedAt", Value: now},
		}

		b, err := bson.Marshal(doc)
		if err != nil {
			t.Fatalf("failed to marshal bson.D: %v", err)
		}

		var c models.Conversation
		if err := bson.Unmarshal(b, &c); err != nil {
			t.Fatalf("failed to unmarshal Conversation BSON: %v", err)
		}

		if c.ID != convOID.Hex() {
			t.Errorf("expected ID '%s', got '%s'", convOID.Hex(), c.ID)
		}
		if len(c.Participants) != 2 || c.Participants[0] != p1OID.Hex() || c.Participants[1] != p2OID.Hex() {
			t.Errorf("expected participants [%s, %s], got %v", p1OID.Hex(), p2OID.Hex(), c.Participants)
		}
		if c.LastMessage != "Hey there" {
			t.Errorf("expected lastMessage 'Hey there', got '%s'", c.LastMessage)
		}
	})

	t.Run("Decodes BSON with string _id and string participants", func(t *testing.T) {
		doc := bson.D{
			{Key: "_id", Value: "legacy_string_conv_id"},
			{Key: "participants", Value: bson.A{"user_a", "user_b"}},
			{Key: "lastMessage", Value: "String IDs"},
		}

		b, err := bson.Marshal(doc)
		if err != nil {
			t.Fatalf("failed to marshal bson.D: %v", err)
		}

		var c models.Conversation
		if err := bson.Unmarshal(b, &c); err != nil {
			t.Fatalf("failed to unmarshal Conversation BSON: %v", err)
		}

		if c.ID != "legacy_string_conv_id" {
			t.Errorf("expected ID 'legacy_string_conv_id', got '%s'", c.ID)
		}
		if len(c.Participants) != 2 || c.Participants[0] != "user_a" || c.Participants[1] != "user_b" {
			t.Errorf("expected participants ['user_a', 'user_b'], got %v", c.Participants)
		}
	})

	t.Run("Marshals back to BSON preserving ObjectID if valid hex", func(t *testing.T) {
		convOID := bson.NewObjectID()
		p1OID := bson.NewObjectID()
		p2OID := bson.NewObjectID()

		c := models.Conversation{
			ID:           convOID.Hex(),
			Participants: []string{p1OID.Hex(), p2OID.Hex()},
			LastMessage:  "Testing marshal",
		}

		b, err := bson.Marshal(c)
		if err != nil {
			t.Fatalf("failed to marshal Conversation to BSON: %v", err)
		}

		var raw bson.Raw
		if err := bson.Unmarshal(b, &raw); err != nil {
			t.Fatalf("failed to unmarshal into raw: %v", err)
		}

		idVal, err := raw.LookupErr("_id")
		if err != nil {
			t.Fatalf("_id missing in marshaled BSON: %v", err)
		}
		if oid, ok := idVal.ObjectIDOK(); !ok || oid != convOID {
			t.Errorf("expected _id to be ObjectID %s, got %v", convOID.Hex(), idVal)
		}
	})
}
