package models_test

import (
	"encoding/json"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/models"
)

func TestMessageJSONSerialization(t *testing.T) {
	msgOID := bson.NewObjectID()
	convOID := bson.NewObjectID()
	senderOID := bson.NewObjectID()
	now := time.Now().Truncate(time.Millisecond)

	msg := models.Message{
		ID:             msgOID.Hex(),
		ConversationID: convOID.Hex(),
		Sender:         senderOID.Hex(),
		Text:           "Check this out!",
		MediaURL:       "https://res.cloudinary.com/testcloud/image/upload/reviewpedia_chat/sample.jpg",
		MediaType:      "image",
		MediaSize:      204800,
		Location: &models.MessageLocation{
			Lat:     12.9716,
			Lng:     77.5946,
			Address: "Bangalore, India",
		},
		Read:      false,
		CreatedAt: now,
	}

	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("failed to marshal Message: %v", err)
	}

	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	if raw["id"] != msgOID.Hex() {
		t.Errorf("expected id '%s', got '%v'", msgOID.Hex(), raw["id"])
	}
	if raw["_id"] != msgOID.Hex() {
		t.Errorf("expected _id '%s', got '%v'", msgOID.Hex(), raw["_id"])
	}
	if raw["conversationId"] != convOID.Hex() {
		t.Errorf("expected conversationId '%s', got '%v'", convOID.Hex(), raw["conversationId"])
	}
	if raw["sender"] != senderOID.Hex() {
		t.Errorf("expected sender '%s', got '%v'", senderOID.Hex(), raw["sender"])
	}
	if raw["mediaType"] != "image" {
		t.Errorf("expected mediaType 'image', got '%v'", raw["mediaType"])
	}
	if raw["mediaSize"] != float64(204800) {
		t.Errorf("expected mediaSize 204800, got '%v'", raw["mediaSize"])
	}
	loc, ok := raw["location"].(map[string]interface{})
	if !ok || loc["lat"] != 12.9716 || loc["address"] != "Bangalore, India" {
		t.Errorf("expected location details, got '%v'", raw["location"])
	}
}

func TestMessageBSONDecoding(t *testing.T) {
	t.Run("Decodes BSON with ObjectID fields", func(t *testing.T) {
		msgOID := bson.NewObjectID()
		convOID := bson.NewObjectID()
		senderOID := bson.NewObjectID()
		now := time.Now().Truncate(time.Millisecond)

		doc := bson.D{
			{Key: "_id", Value: msgOID},
			{Key: "conversationId", Value: convOID},
			{Key: "sender", Value: senderOID},
			{Key: "text", Value: "Hello BSON"},
			{Key: "mediaUrl", Value: "https://example.com/pic.png"},
			{Key: "mediaType", Value: "image"},
			{Key: "mediaSize", Value: int64(1024)},
			{Key: "read", Value: true},
			{Key: "readAt", Value: now},
			{Key: "createdAt", Value: now},
		}

		b, err := bson.Marshal(doc)
		if err != nil {
			t.Fatalf("failed to marshal bson.D: %v", err)
		}

		var m models.Message
		if err := bson.Unmarshal(b, &m); err != nil {
			t.Fatalf("failed to unmarshal Message BSON: %v", err)
		}

		if m.ID != msgOID.Hex() {
			t.Errorf("expected ID '%s', got '%s'", msgOID.Hex(), m.ID)
		}
		if m.ConversationID != convOID.Hex() {
			t.Errorf("expected ConversationID '%s', got '%s'", convOID.Hex(), m.ConversationID)
		}
		if m.Sender != senderOID.Hex() {
			t.Errorf("expected Sender '%s', got '%s'", senderOID.Hex(), m.Sender)
		}
		if !m.Read {
			t.Errorf("expected Read to be true")
		}
		if m.ReadAt == nil || !m.ReadAt.Equal(now) {
			t.Errorf("expected ReadAt %v, got %v", now, m.ReadAt)
		}
	})

	t.Run("Decodes BSON with string fields", func(t *testing.T) {
		doc := bson.D{
			{Key: "_id", Value: "string_msg_id"},
			{Key: "conversationId", Value: "string_conv_id"},
			{Key: "sender", Value: "string_user_id"},
			{Key: "text", Value: "String IDs"},
			{Key: "mediaType", Value: "none"},
			{Key: "read", Value: false},
		}

		b, err := bson.Marshal(doc)
		if err != nil {
			t.Fatalf("failed to marshal bson.D: %v", err)
		}

		var m models.Message
		if err := bson.Unmarshal(b, &m); err != nil {
			t.Fatalf("failed to unmarshal Message BSON: %v", err)
		}

		if m.ID != "string_msg_id" {
			t.Errorf("expected ID 'string_msg_id', got '%s'", m.ID)
		}
		if m.ConversationID != "string_conv_id" {
			t.Errorf("expected ConversationID 'string_conv_id', got '%s'", m.ConversationID)
		}
		if m.Sender != "string_user_id" {
			t.Errorf("expected Sender 'string_user_id', got '%s'", m.Sender)
		}
	})
}
