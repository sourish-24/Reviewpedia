package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Connect initializes a MongoDB client with connection pooling, verifies the connection
// via Ping, and returns a handle to the specified database.
func Connect(ctx context.Context, uri, dbName string) (*mongo.Database, error) {
	if uri == "" {
		return nil, errors.New("mongodb uri is empty")
	}

	clientOpts := options.Client().ApplyURI(uri)
	if err := clientOpts.Validate(); err != nil {
		return nil, fmt.Errorf("invalid mongodb uri: %w", err)
	}

	clientOpts.SetMaxPoolSize(100)
	clientOpts.SetMinPoolSize(10)
	clientOpts.SetMaxConnIdleTime(5 * time.Minute)
	clientOpts.SetBSONOptions(&options.BSONOptions{
		ObjectIDAsHexString: true,
	})

	client, err := mongo.Connect(clientOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to create mongodb client: %w", err)
	}

	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		return nil, fmt.Errorf("failed to ping mongodb: %w", err)
	}

	if dbName == "" {
		dbName = "reviewpedia"
	}

	return client.Database(dbName), nil
}

// GetRequiredIndexes returns the collection-to-index mappings required by Reviewpedia.
// These indexes prevent unindexed full-collection scans on chat, reviews, and users.
func GetRequiredIndexes() map[string][]mongo.IndexModel {
	return map[string][]mongo.IndexModel{
		"messages": {
			{
				Keys: bson.D{
					{Key: "conversationId", Value: 1},
					{Key: "createdAt", Value: 1},
				},
			},
			{
				Keys: bson.D{
					{Key: "conversationId", Value: 1},
					{Key: "sender", Value: 1},
					{Key: "read", Value: 1},
				},
			},
		},
		"conversations": {
			{
				Keys: bson.D{
					{Key: "participants", Value: 1},
				},
			},
			{
				Keys: bson.D{
					{Key: "updatedAt", Value: -1},
				},
			},
		},
		"reviews": {
			{
				Keys: bson.D{
					{Key: "product.name", Value: "text"},
					{Key: "product.brand", Value: "text"},
					{Key: "review.text", Value: "text"},
					{Key: "location.city", Value: "text"},
				},
			},
			{
				Keys: bson.D{
					{Key: "location.h3Index", Value: 1},
				},
			},
			{
				Keys: bson.D{
					{Key: "product.category", Value: 1},
				},
			},
			{
				Keys: bson.D{
					{Key: "user.id", Value: 1},
				},
			},
			{
				Keys: bson.D{
					{Key: "user.name", Value: 1},
				},
			},
		},
		"comments": {
			{
				Keys: bson.D{
					{Key: "reviewId", Value: 1},
					{Key: "createdAt", Value: -1},
				},
			},
			{
				Keys: bson.D{
					{Key: "parentId", Value: 1},
				},
			},
		},
		"snippets": {
			{
				Keys: bson.D{
					{Key: "product.name", Value: "text"},
					{Key: "product.brand", Value: "text"},
					{Key: "caption", Value: "text"},
				},
			},
			{
				Keys: bson.D{
					{Key: "product.category", Value: 1},
				},
			},
			{
				Keys: bson.D{
					{Key: "createdAt", Value: -1},
				},
			},
		},
		"users": {
			{
				Keys:    bson.D{{Key: "username", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
			{
				Keys:    bson.D{{Key: "email", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		"emailotps": {
			{
				Keys: bson.D{
					{Key: "email", Value: 1},
					{Key: "purpose", Value: 1},
				},
			},
			{
				Keys:    bson.D{{Key: "createdAt", Value: 1}},
				Options: options.Index().SetExpireAfterSeconds(600),
			},
		},
		"b2b_clients": {
			{
				Keys:    bson.D{{Key: "client_id", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
			{
				Keys: bson.D{{Key: "companyName", Value: 1}},
			},
		},
		"outreach_logs": {
			{
				Keys: bson.D{{Key: "brandName", Value: 1}},
			},
			{
				Keys: bson.D{{Key: "date", Value: -1}},
			},
		},
	}
}

// EnsureIndexes creates or verifies all required indexes across collections.
func EnsureIndexes(ctx context.Context, db *mongo.Database) error {
	indexes := GetRequiredIndexes()
	for colName, models := range indexes {
		col := db.Collection(colName)
		var verified []string
		for _, m := range models {
			name, err := col.Indexes().CreateOne(ctx, m)
			if err != nil {
				// If index already exists with another name or identical spec, tolerate gracefully
				errMsg := err.Error()
				if strings.Contains(errMsg, "already exists") ||
					strings.Contains(errMsg, "IndexOptionsConflict") ||
					strings.Contains(errMsg, "IndexKeySpecsConflict") {
					log.Printf("MongoDB: index on '%s' already exists with matching spec (%v), keeping existing.", colName, err)
					continue
				}
				return fmt.Errorf("failed ensuring index on %s: %w", colName, err)
			}
			verified = append(verified, name)
		}
		log.Printf("MongoDB: verified %d indexes on collection '%s': %v", len(verified), colName, verified)
	}
	return nil
}
