package services

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/websocket"
)

var (
	ErrConversationNotFound = errors.New("Conversation not found")
	ErrMessageNotFound      = errors.New("Message not found")
	ErrUserNotFound         = errors.New("User not found")
	ErrUnauthorizedChat     = errors.New("Not authorized to perform this chat action")
)

// DeleteMessageResult represents the result returned after deleting a message.
type DeleteMessageResult struct {
	ConversationID string `json:"conversationId"`
	NewLastMessage string `json:"newLastMessage"`
}

// ChatMediaResult represents uploaded media details for a chat attachment.
type ChatMediaResult struct {
	MediaURL  string `json:"mediaUrl"`
	MediaType string `json:"mediaType"`
	MediaSize int64  `json:"mediaSize"`
}

// ChatService manages chat threads, messages, real-time events, and media attachments.
type ChatService struct {
	db       *mongo.Database
	mediaSvc *MediaService
	hub      *websocket.Hub
}

// NewChatService creates and returns a new ChatService.
func NewChatService(db *mongo.Database, mediaSvc *MediaService, hub *websocket.Hub) *ChatService {
	return &ChatService{
		db:       db,
		mediaSvc: mediaSvc,
		hub:      hub,
	}
}

// GetDB returns the database instance.
func (s *ChatService) GetDB() *mongo.Database {
	return s.db
}

// buildIDFilter returns a BSON filter matching either the hex string or the parsed ObjectID.
func buildIDFilter(field string, id string) bson.M {
	if oid, err := bson.ObjectIDFromHex(id); err == nil {
		return bson.M{field: bson.M{"$in": bson.A{id, oid}}}
	}
	return bson.M{field: id}
}

// buildIDArrayFilter returns a BSON filter matching a document whose array field contains the ID.
func buildIDArrayFilter(field string, id string) bson.M {
	if oid, err := bson.ObjectIDFromHex(id); err == nil {
		return bson.M{field: bson.M{"$in": bson.A{id, oid}}}
	}
	return bson.M{field: id}
}

// CreateOrGetConversation finds an existing conversation between two users or creates a new one atomically.
func (s *ChatService) CreateOrGetConversation(ctx context.Context, currentUserID, targetUsername string) (*models.ConversationResponse, error) {
	userColl := s.db.Collection("users")
	var target models.User
	if err := userColl.FindOne(ctx, bson.M{"username": targetUsername}).Decode(&target); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("failed to query target user: %w", err)
	}

	targetUserID := target.ID.Hex()

	// Check for existing conversation with both participants
	convColl := s.db.Collection("conversations")
	var existing models.Conversation

	// Support both string and ObjectID representations in participants
	p1Vals := bson.A{currentUserID}
	if oid, err := bson.ObjectIDFromHex(currentUserID); err == nil {
		p1Vals = append(p1Vals, oid)
	}
	p2Vals := bson.A{targetUserID}
	if oid, err := bson.ObjectIDFromHex(targetUserID); err == nil {
		p2Vals = append(p2Vals, oid)
	}

	filter := bson.M{
		"$and": []bson.M{
			{"participants": bson.M{"$in": p1Vals}},
			{"participants": bson.M{"$in": p2Vals}},
			{"participants": bson.M{"$size": 2}},
		},
	}

	err := convColl.FindOne(ctx, filter).Decode(&existing)
	if err == nil {
		return s.populateConversation(ctx, existing, 0)
	} else if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("failed to check existing conversation: %w", err)
	}

	// Not found: Atomic upsert with sorted participant IDs as BSON ObjectIDs
	sorted := []string{currentUserID, targetUserID}
	sort.Strings(sorted)

	sortedParticipants := bson.A{}
	for _, idStr := range sorted {
		if oid, err := bson.ObjectIDFromHex(idStr); err == nil {
			sortedParticipants = append(sortedParticipants, oid)
		} else {
			sortedParticipants = append(sortedParticipants, idStr)
		}
	}

	now := time.Now().Truncate(time.Millisecond)
	upsertFilter := bson.M{"participants": sortedParticipants}
	upsertUpdate := bson.M{
		"$setOnInsert": bson.M{
			"participants":  sortedParticipants,
			"lastMessage":   "Conversation started",
			"lastMessageAt": now,
			"createdAt":     now,
			"updatedAt":     now,
		},
	}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)

	var created models.Conversation
	if err := convColl.FindOneAndUpdate(ctx, upsertFilter, upsertUpdate, opts).Decode(&created); err != nil {
		return nil, fmt.Errorf("failed to upsert conversation: %w", err)
	}

	return s.populateConversation(ctx, created, 0)
}

// GetConversations returns all conversations for a user with unread counts and populated participants.
func (s *ChatService) GetConversations(ctx context.Context, userID string) ([]models.ConversationResponse, error) {
	convColl := s.db.Collection("conversations")
	msgColl := s.db.Collection("messages")

	filter := buildIDArrayFilter("participants", userID)
	opts := options.Find().SetSort(bson.D{
		{Key: "lastMessageAt", Value: -1},
		{Key: "updatedAt", Value: -1},
	})

	cursor, err := convColl.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to find conversations: %w", err)
	}
	defer cursor.Close(ctx)

	var conversations []models.Conversation
	if err := cursor.All(ctx, &conversations); err != nil {
		return nil, fmt.Errorf("failed to decode conversations: %w", err)
	}

	if len(conversations) == 0 {
		return []models.ConversationResponse{}, nil
	}

	// Collect conversation IDs for aggregation
	convIDSet := bson.A{}
	for _, c := range conversations {
		convIDSet = append(convIDSet, c.ID)
		if oid, err := bson.ObjectIDFromHex(c.ID); err == nil {
			convIDSet = append(convIDSet, oid)
		}
	}

	senderExclusions := bson.A{userID}
	if oid, err := bson.ObjectIDFromHex(userID); err == nil {
		senderExclusions = append(senderExclusions, oid)
	}

	// Aggregate unread counts via indexed fields
	pipeline := mongo.Pipeline{
		{
			{Key: "$match", Value: bson.M{
				"conversationId": bson.M{"$in": convIDSet},
				"sender":         bson.M{"$nin": senderExclusions},
				"read":           bson.M{"$ne": true},
			}},
		},
		{
			{Key: "$group", Value: bson.M{
				"_id":   "$conversationId",
				"count": bson.M{"$sum": 1},
			}},
		},
	}

	aggCursor, err := msgColl.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate unread counts: %w", err)
	}
	defer aggCursor.Close(ctx)

	unreadMap := make(map[string]int)
	for aggCursor.Next(ctx) {
		var item struct {
			ID    any `bson:"_id"`
			Count int `bson:"count"`
		}
		if err := aggCursor.Decode(&item); err == nil {
			idStr := ""
			if oid, ok := item.ID.(bson.ObjectID); ok {
				idStr = oid.Hex()
			} else if s, ok := item.ID.(string); ok {
				idStr = s
			}
			if idStr != "" {
				unreadMap[idStr] = item.Count
			}
		}
	}

	// Pre-fetch all user profiles across all conversations
	allUserIDs := make(map[string]struct{})
	for _, c := range conversations {
		for _, p := range c.Participants {
			allUserIDs[p] = struct{}{}
		}
	}

	usersMap := s.batchFetchUsers(ctx, allUserIDs)

	results := make([]models.ConversationResponse, 0, len(conversations))
	for _, c := range conversations {
		parts := make([]models.ChatParticipant, 0, len(c.Participants))
		for _, pID := range c.Participants {
			if u, ok := usersMap[pID]; ok {
				parts = append(parts, u)
			} else {
				parts = append(parts, models.ChatParticipant{
					ID:         pID,
					Username:   "Deleted User",
					ProfilePic: "",
				})
			}
		}

		results = append(results, models.ConversationResponse{
			ID:            c.ID,
			IDHex:         c.ID,
			Participants:  parts,
			LastMessage:   c.LastMessage,
			LastMessageAt: c.LastMessageAt,
			UnreadCount:   unreadMap[c.ID],
			CreatedAt:     c.CreatedAt,
			UpdatedAt:     c.UpdatedAt,
		})
	}

	return results, nil
}

// GetUnreadCount calculates the total unread messages across all conversations for the user.
func (s *ChatService) GetUnreadCount(ctx context.Context, userID string) (int64, error) {
	convColl := s.db.Collection("conversations")
	msgColl := s.db.Collection("messages")

	filter := buildIDArrayFilter("participants", userID)
	cursor, err := convColl.Find(ctx, filter, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		return 0, fmt.Errorf("failed to query user conversations: %w", err)
	}
	defer cursor.Close(ctx)

	convIDs := bson.A{}
	for cursor.Next(ctx) {
		var doc struct {
			ID any `bson:"_id"`
		}
		if err := cursor.Decode(&doc); err == nil {
			if oid, ok := doc.ID.(bson.ObjectID); ok {
				convIDs = append(convIDs, oid.Hex())
				convIDs = append(convIDs, oid)
			} else if s, ok := doc.ID.(string); ok {
				convIDs = append(convIDs, s)
				if oid, err := bson.ObjectIDFromHex(s); err == nil {
					convIDs = append(convIDs, oid)
				}
			}
		}
	}

	if len(convIDs) == 0 {
		return 0, nil
	}

	senderExclusions := bson.A{userID}
	if oid, err := bson.ObjectIDFromHex(userID); err == nil {
		senderExclusions = append(senderExclusions, oid)
	}

	count, err := msgColl.CountDocuments(ctx, bson.M{
		"conversationId": bson.M{"$in": convIDs},
		"sender":         bson.M{"$nin": senderExclusions},
		"read":           bson.M{"$ne": true},
	})
	if err != nil {
		return 0, fmt.Errorf("failed to count unread messages: %w", err)
	}

	return count, nil
}

// GetMessages retrieves messages for a conversation, marks incoming messages as read, and emits real-time read receipts.
func (s *ChatService) GetMessages(ctx context.Context, conversationID, userID string) ([]models.MessageResponse, error) {
	msgColl := s.db.Collection("messages")
	convColl := s.db.Collection("conversations")

	// 1. Mark unread messages sent by the other user as read
	convIDFilter := bson.A{conversationID}
	if oid, err := bson.ObjectIDFromHex(conversationID); err == nil {
		convIDFilter = append(convIDFilter, oid)
	}
	senderExclusions := bson.A{userID}
	if oid, err := bson.ObjectIDFromHex(userID); err == nil {
		senderExclusions = append(senderExclusions, oid)
	}

	now := time.Now().Truncate(time.Millisecond)
	updateRes, err := msgColl.UpdateMany(ctx, bson.M{
		"conversationId": bson.M{"$in": convIDFilter},
		"sender":         bson.M{"$nin": senderExclusions},
		"read":           bson.M{"$ne": true},
	}, bson.M{
		"$set": bson.M{
			"read":   true,
			"readAt": now,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to mark messages as read: %w", err)
	}

	// 2. Notify other participant via Hub if read receipts changed
	if updateRes.ModifiedCount > 0 && s.hub != nil {
		var conv models.Conversation
		if err := convColl.FindOne(ctx, buildIDFilter("_id", conversationID)).Decode(&conv); err == nil {
			for _, p := range conv.Participants {
				if p != userID {
					s.hub.BroadcastToUser(p, "messages_read", map[string]interface{}{
						"conversationId": conversationID,
						"readerId":       userID,
					})
				}
			}
			s.hub.BroadcastToUser(userID, "unread_count_update", map[string]interface{}{
				"conversationId": conversationID,
			})
		}
	}

	// 3. Fetch all messages ordered by createdAt ascending
	cursor, err := msgColl.Find(ctx, bson.M{
		"conversationId": bson.M{"$in": convIDFilter},
	}, options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("failed to fetch messages: %w", err)
	}
	defer cursor.Close(ctx)

	var rawMessages []models.Message
	if err := cursor.All(ctx, &rawMessages); err != nil {
		return nil, fmt.Errorf("failed to decode messages: %w", err)
	}

	// Batch fetch senders
	senderIDs := make(map[string]struct{})
	for _, m := range rawMessages {
		if m.Sender != "" {
			senderIDs[m.Sender] = struct{}{}
		}
	}
	usersMap := s.batchFetchUsers(ctx, senderIDs)

	responses := make([]models.MessageResponse, 0, len(rawMessages))
	for _, m := range rawMessages {
		sender := models.ChatParticipant{
			ID:         m.Sender,
			Username:   "Deleted User",
			ProfilePic: "",
		}
		if u, ok := usersMap[m.Sender]; ok {
			sender = u
		}

		responses = append(responses, models.MessageResponse{
			ID:             m.ID,
			IDHex:          m.ID,
			ConversationID: m.ConversationID,
			Sender:         sender,
			Text:           m.Text,
			MediaURL:       m.MediaURL,
			MediaType:      m.MediaType,
			MediaSize:      m.MediaSize,
			Location:       m.Location,
			Read:           m.Read,
			ReadAt:         m.ReadAt,
			CreatedAt:      m.CreatedAt,
			UpdatedAt:      m.UpdatedAt,
		})
	}

	return responses, nil
}

// SendMessage saves a new message, updates conversation last message metadata, increments storage quota, and emits real-time events.
func (s *ChatService) SendMessage(ctx context.Context, conversationID, senderID, text, mediaURL, mediaType string, mediaSize int64, location *models.MessageLocation, receiverID string) (*models.MessageResponse, error) {
	msgColl := s.db.Collection("messages")
	convColl := s.db.Collection("conversations")
	userColl := s.db.Collection("users")

	if mediaType == "" {
		mediaType = "none"
	}

	now := time.Now().Truncate(time.Millisecond)
	msgOID := bson.NewObjectID()
	newMsg := models.Message{
		ID:             msgOID.Hex(),
		ConversationID: conversationID,
		Sender:         senderID,
		Text:           text,
		MediaURL:       mediaURL,
		MediaType:      mediaType,
		MediaSize:      mediaSize,
		Location:       location,
		Read:           false,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if _, err := msgColl.InsertOne(ctx, newMsg); err != nil {
		return nil, fmt.Errorf("failed to insert message: %w", err)
	}

	// Increment user's totalMediaBytes if media attached
	if mediaSize > 0 {
		_, _ = userColl.UpdateOne(ctx, buildIDFilter("_id", senderID), bson.M{
			"$inc": bson.M{"totalMediaBytes": mediaSize},
		})
	}

	// Update conversation's last message text and timestamp
	lastMsgText := text
	if strings.TrimSpace(text) == "" && mediaURL != "" {
		lastMsgText = fmt.Sprintf("[Attached %s]", mediaType)
	} else if strings.TrimSpace(text) == "" && location != nil {
		lastMsgText = "[Shared Location]"
	}

	convFilter := buildIDFilter("_id", conversationID)
	_, _ = convColl.UpdateOne(ctx, convFilter, bson.M{
		"$set": bson.M{
			"lastMessage":   lastMsgText,
			"lastMessageAt": now,
			"updatedAt":     now,
		},
	})

	// Populate sender
	senderParticipant := models.ChatParticipant{
		ID:         senderID,
		Username:   "Deleted User",
		ProfilePic: "",
	}
	var senderUser models.User
	if err := userColl.FindOne(ctx, buildIDFilter("_id", senderID)).Decode(&senderUser); err == nil {
		senderParticipant.ID = senderUser.ID.Hex()
		senderParticipant.Username = senderUser.Username
		senderParticipant.ProfilePic = senderUser.ProfilePic
	}

	resp := models.MessageResponse{
		ID:             newMsg.ID,
		IDHex:          newMsg.ID,
		ConversationID: conversationID,
		Sender:         senderParticipant,
		Text:           newMsg.Text,
		MediaURL:       newMsg.MediaURL,
		MediaType:      newMsg.MediaType,
		MediaSize:      newMsg.MediaSize,
		Location:       newMsg.Location,
		Read:           newMsg.Read,
		CreatedAt:      newMsg.CreatedAt,
		UpdatedAt:      newMsg.UpdatedAt,
	}

	// Resolve receiverID if not provided
	if receiverID == "" {
		var conv models.Conversation
		if err := convColl.FindOne(ctx, convFilter).Decode(&conv); err == nil {
			for _, p := range conv.Participants {
				if p != senderID {
					receiverID = p
					break
				}
			}
		}
	}

	// Emit WebSocket event to receiver
	if receiverID != "" && s.hub != nil {
		s.hub.BroadcastToUser(receiverID, "receive_message", resp)
		s.hub.BroadcastToUser(receiverID, "unread_count_update", map[string]interface{}{
			"conversationId": conversationID,
		})
	}

	return &resp, nil
}

// MarkConversationAsRead marks all unread incoming messages in a conversation as read and emits real-time events.
func (s *ChatService) MarkConversationAsRead(ctx context.Context, conversationID, readerID string) (int64, error) {
	convColl := s.db.Collection("conversations")
	msgColl := s.db.Collection("messages")

	var conv models.Conversation
	if err := convColl.FindOne(ctx, buildIDFilter("_id", conversationID)).Decode(&conv); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return 0, ErrConversationNotFound
		}
		return 0, fmt.Errorf("failed to find conversation: %w", err)
	}

	convIDFilter := bson.A{conversationID}
	if oid, err := bson.ObjectIDFromHex(conversationID); err == nil {
		convIDFilter = append(convIDFilter, oid)
	}
	senderExclusions := bson.A{readerID}
	if oid, err := bson.ObjectIDFromHex(readerID); err == nil {
		senderExclusions = append(senderExclusions, oid)
	}

	now := time.Now().Truncate(time.Millisecond)
	updateRes, err := msgColl.UpdateMany(ctx, bson.M{
		"conversationId": bson.M{"$in": convIDFilter},
		"sender":         bson.M{"$nin": senderExclusions},
		"read":           bson.M{"$ne": true},
	}, bson.M{
		"$set": bson.M{
			"read":   true,
			"readAt": now,
		},
	})
	if err != nil {
		return 0, fmt.Errorf("failed to update messages read status: %w", err)
	}

	if s.hub != nil {
		for _, p := range conv.Participants {
			if p != readerID {
				s.hub.BroadcastToUser(p, "messages_read", map[string]interface{}{
					"conversationId": conversationID,
					"readerId":       readerID,
				})
			}
		}
		s.hub.BroadcastToUser(readerID, "unread_count_update", map[string]interface{}{
			"conversationId": conversationID,
		})
	}

	return updateRes.ModifiedCount, nil
}

// DeleteConversation deletes a conversation and all its messages, cleans up Cloudinary assets, and decrements media storage.
func (s *ChatService) DeleteConversation(ctx context.Context, conversationID, userID string) error {
	convColl := s.db.Collection("conversations")
	msgColl := s.db.Collection("messages")
	userColl := s.db.Collection("users")

	var conv models.Conversation
	if err := convColl.FindOne(ctx, buildIDFilter("_id", conversationID)).Decode(&conv); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrConversationNotFound
		}
		return fmt.Errorf("failed to find conversation: %w", err)
	}

	// Verify user is a participant
	isParticipant := false
	for _, p := range conv.Participants {
		if p == userID {
			isParticipant = true
			break
		}
	}
	if !isParticipant {
		return ErrUnauthorizedChat
	}

	// Find all messages to clean up media
	convIDFilter := bson.A{conversationID}
	if oid, err := bson.ObjectIDFromHex(conversationID); err == nil {
		convIDFilter = append(convIDFilter, oid)
	}

	cursor, err := msgColl.Find(ctx, bson.M{"conversationId": bson.M{"$in": convIDFilter}})
	if err == nil {
		var messages []models.Message
		_ = cursor.All(ctx, &messages)
		cursor.Close(ctx)

		for _, msg := range messages {
			if msg.MediaURL != "" {
				publicID := ExtractPublicID(msg.MediaURL)
				if publicID != "" && s.mediaSvc != nil {
					_ = s.mediaSvc.Delete(ctx, publicID, msg.MediaType)
				}
				if msg.MediaSize > 0 && msg.Sender != "" {
					var u models.User
					if err := userColl.FindOne(ctx, buildIDFilter("_id", msg.Sender)).Decode(&u); err == nil {
						newTotal := u.TotalMediaBytes - msg.MediaSize
						if newTotal < 0 {
							newTotal = 0
						}
						_, _ = userColl.UpdateOne(ctx, buildIDFilter("_id", msg.Sender), bson.M{
							"$set": bson.M{"totalMediaBytes": newTotal},
						})
					}
				}
			}
		}
	}

	// Delete all messages
	_, _ = msgColl.DeleteMany(ctx, bson.M{"conversationId": bson.M{"$in": convIDFilter}})

	// Delete conversation
	if _, err := convColl.DeleteOne(ctx, buildIDFilter("_id", conversationID)); err != nil {
		return fmt.Errorf("failed to delete conversation: %w", err)
	}

	return nil
}

// DeleteMessage deletes a single message, cleans up its Cloudinary asset, decrements storage quota, and recalibrates the conversation's last message.
func (s *ChatService) DeleteMessage(ctx context.Context, messageID, userID string) (*DeleteMessageResult, error) {
	msgColl := s.db.Collection("messages")
	convColl := s.db.Collection("conversations")
	userColl := s.db.Collection("users")

	var msg models.Message
	if err := msgColl.FindOne(ctx, buildIDFilter("_id", messageID)).Decode(&msg); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrMessageNotFound
		}
		return nil, fmt.Errorf("failed to find message: %w", err)
	}

	// Verify user is sender
	if msg.Sender != userID {
		return nil, ErrUnauthorizedChat
	}

	// Clean up Cloudinary asset
	if msg.MediaURL != "" {
		publicID := ExtractPublicID(msg.MediaURL)
		if publicID != "" && s.mediaSvc != nil {
			_ = s.mediaSvc.Delete(ctx, publicID, msg.MediaType)
		}
		if msg.MediaSize > 0 {
			var u models.User
			if err := userColl.FindOne(ctx, buildIDFilter("_id", msg.Sender)).Decode(&u); err == nil {
				newTotal := u.TotalMediaBytes - msg.MediaSize
				if newTotal < 0 {
					newTotal = 0
				}
				_, _ = userColl.UpdateOne(ctx, buildIDFilter("_id", msg.Sender), bson.M{
					"$set": bson.M{"totalMediaBytes": newTotal},
				})
			}
		}
	}

	convID := msg.ConversationID

	// Delete the message document
	if _, err := msgColl.DeleteOne(ctx, buildIDFilter("_id", messageID)); err != nil {
		return nil, fmt.Errorf("failed to delete message document: %w", err)
	}

	// Fetch new last message for conversation
	convIDFilter := bson.A{convID}
	if oid, err := bson.ObjectIDFromHex(convID); err == nil {
		convIDFilter = append(convIDFilter, oid)
	}

	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(1)
	remCursor, err := msgColl.Find(ctx, bson.M{"conversationId": bson.M{"$in": convIDFilter}}, opts)
	newLastMessage := "Conversation started"
	newLastAt := time.Now().Truncate(time.Millisecond)

	if err == nil {
		var remaining []models.Message
		if err := remCursor.All(ctx, &remaining); err == nil && len(remaining) > 0 {
			last := remaining[0]
			if strings.TrimSpace(last.Text) != "" {
				newLastMessage = last.Text
			} else if last.MediaURL != "" {
				newLastMessage = fmt.Sprintf("[Attached %s]", last.MediaType)
			} else if last.Location != nil {
				newLastMessage = "[Shared Location]"
			}
			newLastAt = last.CreatedAt
		}
		remCursor.Close(ctx)
	}

	// Update conversation with new last message
	_, _ = convColl.UpdateOne(ctx, buildIDFilter("_id", convID), bson.M{
		"$set": bson.M{
			"lastMessage":   newLastMessage,
			"lastMessageAt": newLastAt,
			"updatedAt":     time.Now().Truncate(time.Millisecond),
		},
	})

	// Emit deletion event to other participant
	var conv models.Conversation
	if err := convColl.FindOne(ctx, buildIDFilter("_id", convID)).Decode(&conv); err == nil {
		for _, p := range conv.Participants {
			if p != userID && s.hub != nil {
				s.hub.BroadcastToUser(p, "message_deleted", map[string]interface{}{
					"messageId":      messageID,
					"conversationId": convID,
				})
				s.hub.BroadcastToUser(p, "unread_count_update", map[string]interface{}{
					"conversationId": convID,
				})
			}
		}
	}

	return &DeleteMessageResult{
		ConversationID: convID,
		NewLastMessage: newLastMessage,
	}, nil
}

// UploadChatMedia verifies user storage quota and uploads media directly to Cloudinary in folder `reviewpedia_chat`.
func (s *ChatService) UploadChatMedia(ctx context.Context, userID, filename string, data []byte, contentType string) (*ChatMediaResult, error) {
	userColl := s.db.Collection("users")
	var u models.User
	if err := userColl.FindOne(ctx, buildIDFilter("_id", userID)).Decode(&u); err != nil {
		return nil, fmt.Errorf("failed to query user for quota verification: %w", err)
	}

	fileSize := int64(len(data))
	if err := CheckQuota(u.TotalMediaBytes, fileSize); err != nil {
		return nil, err
	}

	mediaItem, err := s.mediaSvc.UploadToFolder(ctx, "reviewpedia_chat", filename, data, contentType)
	if err != nil {
		return nil, fmt.Errorf("media upload failed: %w", err)
	}

	mediaType := "image"
	if strings.HasPrefix(contentType, "video/") || mediaItem.Type == "video" {
		mediaType = "video"
	}

	return &ChatMediaResult{
		MediaURL:  mediaItem.URL,
		MediaType: mediaType,
		MediaSize: mediaItem.Size,
	}, nil
}

// populateConversation fills participant profiles and returns a ConversationResponse.
func (s *ChatService) populateConversation(ctx context.Context, c models.Conversation, unreadCount int) (*models.ConversationResponse, error) {
	idSet := make(map[string]struct{})
	for _, p := range c.Participants {
		idSet[p] = struct{}{}
	}

	usersMap := s.batchFetchUsers(ctx, idSet)
	parts := make([]models.ChatParticipant, 0, len(c.Participants))
	for _, pID := range c.Participants {
		if u, ok := usersMap[pID]; ok {
			parts = append(parts, u)
		} else {
			parts = append(parts, models.ChatParticipant{
				ID:         pID,
				Username:   "Deleted User",
				ProfilePic: "",
			})
		}
	}

	return &models.ConversationResponse{
		ID:            c.ID,
		IDHex:         c.ID,
		Participants:  parts,
		LastMessage:   c.LastMessage,
		LastMessageAt: c.LastMessageAt,
		UnreadCount:   unreadCount,
		CreatedAt:     c.CreatedAt,
		UpdatedAt:     c.UpdatedAt,
	}, nil
}

// batchFetchUsers queries user profiles for a set of IDs and returns a lookup map.
func (s *ChatService) batchFetchUsers(ctx context.Context, idSet map[string]struct{}) map[string]models.ChatParticipant {
	usersMap := make(map[string]models.ChatParticipant)
	if len(idSet) == 0 {
		return usersMap
	}

	searchVals := bson.A{}
	for id := range idSet {
		searchVals = append(searchVals, id)
		if oid, err := bson.ObjectIDFromHex(id); err == nil {
			searchVals = append(searchVals, oid)
		}
	}

	userColl := s.db.Collection("users")
	cursor, err := userColl.Find(ctx, bson.M{"_id": bson.M{"$in": searchVals}})
	if err != nil {
		return usersMap
	}
	defer cursor.Close(ctx)

	for cursor.Next(ctx) {
		var u models.User
		if err := cursor.Decode(&u); err == nil {
			hex := u.ID.Hex()
			usersMap[hex] = models.ChatParticipant{
				ID:         hex,
				Username:   u.Username,
				ProfilePic: u.ProfilePic,
			}
		}
	}

	return usersMap
}
