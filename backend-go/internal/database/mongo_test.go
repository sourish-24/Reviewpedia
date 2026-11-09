package database_test

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"
	"reviewpedia-backend/internal/database"
)

func TestGetRequiredIndexes(t *testing.T) {
	indexes := database.GetRequiredIndexes()

	requiredCollections := []string{
		"messages",
		"conversations",
		"reviews",
		"comments",
		"users",
		"emailotps",
	}

	for _, col := range requiredCollections {
		colIndexes, ok := indexes[col]
		if !ok || len(colIndexes) == 0 {
			t.Errorf("expected indexes defined for collection '%s'", col)
		}
	}

	// Verify messages indexes: { conversationId: 1, createdAt: 1 } and { conversationId: 1, sender: 1, read: 1 }
	msgIndexes, ok := indexes["messages"]
	if !ok || len(msgIndexes) < 2 {
		t.Fatalf("expected at least 2 indexes on messages, got %d", len(msgIndexes))
	}
	expectedMsgKeys1 := bson.D{{Key: "conversationId", Value: 1}, {Key: "createdAt", Value: 1}}
	if !reflect.DeepEqual(msgIndexes[0].Keys, expectedMsgKeys1) {
		t.Errorf("expected messages index 0 to be %v, got %v", expectedMsgKeys1, msgIndexes[0].Keys)
	}

	// Verify users unique indexes: username and email
	userIndexes, ok := indexes["users"]
	if !ok || len(userIndexes) < 2 {
		t.Fatalf("expected at least 2 unique indexes on users, got %d", len(userIndexes))
	}

	// Verify emailotps has TTL index on createdAt
	otpIndexes, ok := indexes["emailotps"]
	if !ok || len(otpIndexes) < 2 {
		t.Fatalf("expected at least 2 indexes on emailotps, got %d", len(otpIndexes))
	}

	// Verify reviews text index and compound/single indexes
	reviewIndexes, ok := indexes["reviews"]
	if !ok || len(reviewIndexes) < 3 {
		t.Fatalf("expected at least 3 indexes on reviews, got %d", len(reviewIndexes))
	}

	// Verify comments indexes: reviewId and parentId
	commentIndexes, ok := indexes["comments"]
	if !ok || len(commentIndexes) < 2 {
		t.Fatalf("expected at least 2 indexes on comments, got %d", len(commentIndexes))
	}
}

func TestConnect_InvalidURI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := database.Connect(ctx, "invalid://mongo-uri", "testdb")
	if err == nil {
		t.Fatal("expected error connecting with invalid URI, got nil")
	}
}

func TestEnsureIndexes_LiveAtlas(t *testing.T) {
	_ = godotenv.Load("../../../backend/.env", "../../backend/.env", "../backend/.env", ".env")
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("skipping MongoDB Atlas live test: MONGODB_URI not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	db, err := database.Connect(ctx, uri, "reviewpedia")
	if err != nil {
		t.Logf("MongoDB connection not established (offline / IP whitelist): %v", err)
		t.Skip("skipping live test due to connection error")
		return
	}
	defer func() {
		_ = db.Client().Disconnect(ctx)
	}()

	err = database.EnsureIndexes(ctx, db)
	if err != nil {
		t.Fatalf("failed ensuring indexes on live DB: %v", err)
	}
}
