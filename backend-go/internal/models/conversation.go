package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ChatParticipant represents a populated participant in a conversation or sender in a message.
type ChatParticipant struct {
	ID         string `bson:"_id,omitempty" json:"id"`
	Username   string `bson:"username" json:"username"`
	ProfilePic string `bson:"profilePic" json:"profilePic"`
}

// MarshalJSON provides both "id" and "_id" to guarantee frontend compatibility.
func (p ChatParticipant) MarshalJSON() ([]byte, error) {
	type participantShadow struct {
		ID         string `json:"id"`
		IDHex      string `json:"_id"`
		Username   string `json:"username"`
		ProfilePic string `json:"profilePic"`
	}
	return json.Marshal(participantShadow{
		ID:         p.ID,
		IDHex:      p.ID,
		Username:   p.Username,
		ProfilePic: p.ProfilePic,
	})
}

// UnmarshalBSON safely decodes ChatParticipant whether _id is ObjectID or string.
func (p *ChatParticipant) UnmarshalBSON(data []byte) error {
	var raw bson.Raw
	if err := bson.Unmarshal(data, &raw); err != nil {
		return err
	}
	if val, err := raw.LookupErr("_id"); err == nil {
		if oid, ok := val.ObjectIDOK(); ok {
			p.ID = oid.Hex()
		} else if s, ok := val.StringValueOK(); ok {
			p.ID = s
		}
	}
	if val, err := raw.LookupErr("username"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			p.Username = s
		}
	}
	if val, err := raw.LookupErr("profilePic"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			p.ProfilePic = s
		}
	}
	return nil
}

// Conversation represents a chat thread between participants stored in the `conversations` collection.
type Conversation struct {
	ID            string    `bson:"_id,omitempty" json:"id"`
	Participants  []string  `bson:"participants" json:"participants"`
	LastMessage   string    `bson:"lastMessage" json:"lastMessage"`
	LastMessageAt time.Time `bson:"lastMessageAt" json:"lastMessageAt"`
	CreatedAt     time.Time `bson:"createdAt" json:"createdAt"`
	UpdatedAt     time.Time `bson:"updatedAt" json:"updatedAt"`
}

// MarshalJSON guarantees dual "id" and "_id" in JSON responses.
func (c Conversation) MarshalJSON() ([]byte, error) {
	type conversationShadow struct {
		ID            string    `json:"id"`
		IDHex         string    `json:"_id"`
		Participants  []string  `json:"participants"`
		LastMessage   string    `json:"lastMessage"`
		LastMessageAt time.Time `json:"lastMessageAt"`
		CreatedAt     time.Time `json:"createdAt"`
		UpdatedAt     time.Time `json:"updatedAt"`
	}

	parts := c.Participants
	if parts == nil {
		parts = []string{}
	}

	return json.Marshal(conversationShadow{
		ID:            c.ID,
		IDHex:         c.ID,
		Participants:  parts,
		LastMessage:   c.LastMessage,
		LastMessageAt: c.LastMessageAt,
		CreatedAt:     c.CreatedAt,
		UpdatedAt:     c.UpdatedAt,
	})
}

// UnmarshalJSON parses conversation JSON, accepting both "id" and "_id".
func (c *Conversation) UnmarshalJSON(data []byte) error {
	type conversationShadow struct {
		ID            interface{} `json:"id"`
		IDHex         interface{} `json:"_id"`
		Participants  []string    `json:"participants"`
		LastMessage   string      `json:"lastMessage"`
		LastMessageAt time.Time   `json:"lastMessageAt"`
		CreatedAt     time.Time   `json:"createdAt"`
		UpdatedAt     time.Time   `json:"updatedAt"`
	}

	var s conversationShadow
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}

	idStr := ""
	if str, ok := s.ID.(string); ok && str != "" {
		idStr = str
	}
	if idStr == "" {
		if str, ok := s.IDHex.(string); ok && str != "" {
			idStr = str
		}
	}
	c.ID = idStr
	c.Participants = s.Participants
	if c.Participants == nil {
		c.Participants = []string{}
	}
	c.LastMessage = s.LastMessage
	c.LastMessageAt = s.LastMessageAt
	c.CreatedAt = s.CreatedAt
	c.UpdatedAt = s.UpdatedAt
	return nil
}

// UnmarshalBSON safely decodes Conversation when _id or participants are BSON ObjectIDs or strings.
func (c *Conversation) UnmarshalBSON(data []byte) error {
	var raw bson.Raw
	if err := bson.Unmarshal(data, &raw); err != nil {
		return err
	}

	// 1. Decode _id
	if val, err := raw.LookupErr("_id"); err == nil {
		if oid, ok := val.ObjectIDOK(); ok {
			c.ID = oid.Hex()
		} else if s, ok := val.StringValueOK(); ok {
			c.ID = s
		}
	}

	// 2. Decode participants
	c.Participants = []string{}
	if val, err := raw.LookupErr("participants"); err == nil {
		if arr, ok := val.ArrayOK(); ok {
			elements, err := arr.Values()
			if err == nil {
				for _, elem := range elements {
					if oid, ok := elem.ObjectIDOK(); ok {
						c.Participants = append(c.Participants, oid.Hex())
					} else if s, ok := elem.StringValueOK(); ok {
						c.Participants = append(c.Participants, s)
					}
				}
			}
		}
	}

	// 3. Decode string fields
	if val, err := raw.LookupErr("lastMessage"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			c.LastMessage = s
		}
	}

	// 4. Decode time fields
	if val, err := raw.LookupErr("lastMessageAt"); err == nil {
		if t, ok := val.DateTimeOK(); ok {
			c.LastMessageAt = time.UnixMilli(t)
		} else if t, ok := val.TimeOK(); ok {
			c.LastMessageAt = t
		}
	}
	if val, err := raw.LookupErr("createdAt"); err == nil {
		if t, ok := val.DateTimeOK(); ok {
			c.CreatedAt = time.UnixMilli(t)
		} else if t, ok := val.TimeOK(); ok {
			c.CreatedAt = t
		}
	}
	if val, err := raw.LookupErr("updatedAt"); err == nil {
		if t, ok := val.DateTimeOK(); ok {
			c.UpdatedAt = time.UnixMilli(t)
		} else if t, ok := val.TimeOK(); ok {
			c.UpdatedAt = t
		}
	}

	return nil
}

// MarshalBSON serializes Conversation into BSON, converting hex IDs to BSON ObjectIDs where valid.
func (c Conversation) MarshalBSON() ([]byte, error) {
	doc := bson.D{}

	if c.ID != "" {
		if oid, err := bson.ObjectIDFromHex(c.ID); err == nil {
			doc = append(doc, bson.E{Key: "_id", Value: oid})
		} else {
			doc = append(doc, bson.E{Key: "_id", Value: c.ID})
		}
	}

	if c.Participants != nil {
		arr := bson.A{}
		for _, p := range c.Participants {
			if oid, err := bson.ObjectIDFromHex(p); err == nil {
				arr = append(arr, oid)
			} else {
				arr = append(arr, p)
			}
		}
		doc = append(doc, bson.E{Key: "participants", Value: arr})
	}

	doc = append(doc, bson.E{Key: "lastMessage", Value: c.LastMessage})
	if !c.LastMessageAt.IsZero() {
		doc = append(doc, bson.E{Key: "lastMessageAt", Value: c.LastMessageAt})
	}
	if !c.CreatedAt.IsZero() {
		doc = append(doc, bson.E{Key: "createdAt", Value: c.CreatedAt})
	}
	if !c.UpdatedAt.IsZero() {
		doc = append(doc, bson.E{Key: "updatedAt", Value: c.UpdatedAt})
	}

	return bson.Marshal(doc)
}

// ConversationResponse represents the populated conversation returned to frontend clients.
type ConversationResponse struct {
	ID            string            `json:"id"`
	IDHex         string            `json:"_id"`
	Participants  []ChatParticipant `json:"participants"`
	LastMessage   string            `json:"lastMessage"`
	LastMessageAt time.Time         `json:"lastMessageAt"`
	UnreadCount   int               `json:"unreadCount"`
	CreatedAt     time.Time         `json:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}

// MarshalJSON guarantees dual "id" and "_id" in ConversationResponse.
func (cr ConversationResponse) MarshalJSON() ([]byte, error) {
	type convRespShadow struct {
		ID            string            `json:"id"`
		IDHex         string            `json:"_id"`
		Participants  []ChatParticipant `json:"participants"`
		LastMessage   string            `json:"lastMessage"`
		LastMessageAt time.Time         `json:"lastMessageAt"`
		UnreadCount   int               `json:"unreadCount"`
		CreatedAt     time.Time         `json:"createdAt"`
		UpdatedAt     time.Time         `json:"updatedAt"`
	}

	parts := cr.Participants
	if parts == nil {
		parts = []ChatParticipant{}
	}

	return json.Marshal(convRespShadow{
		ID:            cr.ID,
		IDHex:         cr.ID,
		Participants:  parts,
		LastMessage:   cr.LastMessage,
		LastMessageAt: cr.LastMessageAt,
		UnreadCount:   cr.UnreadCount,
		CreatedAt:     cr.CreatedAt,
		UpdatedAt:     cr.UpdatedAt,
	})
}
