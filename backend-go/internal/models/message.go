package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MessageLocation represents GPS coordinates and address information attached to a message.
type MessageLocation struct {
	Lat     float64 `bson:"lat" json:"lat"`
	Lng     float64 `bson:"lng" json:"lng"`
	Address string  `bson:"address,omitempty" json:"address,omitempty"`
}

// Message represents a chat message stored in the MongoDB `messages` collection.
type Message struct {
	ID             string           `bson:"_id,omitempty" json:"id"`
	ConversationID string           `bson:"conversationId" json:"conversationId"`
	Sender         string           `bson:"sender" json:"sender"`
	Text           string           `bson:"text" json:"text"`
	MediaURL       string           `bson:"mediaUrl,omitempty" json:"mediaUrl,omitempty"`
	MediaType      string           `bson:"mediaType" json:"mediaType"`
	MediaSize      int64            `bson:"mediaSize" json:"mediaSize"`
	Location       *MessageLocation `bson:"location,omitempty" json:"location,omitempty"`
	Read           bool             `bson:"read" json:"read"`
	ReadAt         *time.Time       `bson:"readAt,omitempty" json:"readAt,omitempty"`
	CreatedAt      time.Time        `bson:"createdAt" json:"createdAt"`
	UpdatedAt      time.Time        `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`
}

// MarshalJSON guarantees dual "id" and "_id" in JSON output.
func (m Message) MarshalJSON() ([]byte, error) {
	type messageShadow struct {
		ID             string           `json:"id"`
		IDHex          string           `json:"_id"`
		ConversationID string           `json:"conversationId"`
		Sender         string           `json:"sender"`
		Text           string           `json:"text"`
		MediaURL       string           `json:"mediaUrl,omitempty"`
		MediaType      string           `json:"mediaType"`
		MediaSize      int64            `json:"mediaSize"`
		Location       *MessageLocation `json:"location,omitempty"`
		Read           bool             `json:"read"`
		ReadAt         *time.Time       `json:"readAt,omitempty"`
		CreatedAt      time.Time        `json:"createdAt"`
		UpdatedAt      time.Time        `json:"updatedAt,omitempty"`
	}

	mediaType := m.MediaType
	if mediaType == "" {
		mediaType = "none"
	}

	return json.Marshal(messageShadow{
		ID:             m.ID,
		IDHex:          m.ID,
		ConversationID: m.ConversationID,
		Sender:         m.Sender,
		Text:           m.Text,
		MediaURL:       m.MediaURL,
		MediaType:      mediaType,
		MediaSize:      m.MediaSize,
		Location:       m.Location,
		Read:           m.Read,
		ReadAt:         m.ReadAt,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	})
}

// UnmarshalJSON handles both "id" and "_id" in incoming JSON.
func (m *Message) UnmarshalJSON(data []byte) error {
	type messageShadow struct {
		ID             interface{}      `json:"id"`
		IDHex          interface{}      `json:"_id"`
		ConversationID string           `json:"conversationId"`
		Sender         string           `json:"sender"`
		Text           string           `json:"text"`
		MediaURL       string           `json:"mediaUrl"`
		MediaType      string           `json:"mediaType"`
		MediaSize      int64            `json:"mediaSize"`
		Location       *MessageLocation `json:"location"`
		Read           bool             `json:"read"`
		ReadAt         *time.Time       `json:"readAt"`
		CreatedAt      time.Time        `json:"createdAt"`
		UpdatedAt      time.Time        `json:"updatedAt"`
	}

	var s messageShadow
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

	m.ID = idStr
	m.ConversationID = s.ConversationID
	m.Sender = s.Sender
	m.Text = s.Text
	m.MediaURL = s.MediaURL
	m.MediaType = s.MediaType
	m.MediaSize = s.MediaSize
	m.Location = s.Location
	m.Read = s.Read
	m.ReadAt = s.ReadAt
	m.CreatedAt = s.CreatedAt
	m.UpdatedAt = s.UpdatedAt
	return nil
}

// UnmarshalBSON safely decodes Message when _id, conversationId, or sender are BSON ObjectIDs or strings.
func (m *Message) UnmarshalBSON(data []byte) error {
	var raw bson.Raw
	if err := bson.Unmarshal(data, &raw); err != nil {
		return err
	}

	// 1. _id
	if val, err := raw.LookupErr("_id"); err == nil {
		if oid, ok := val.ObjectIDOK(); ok {
			m.ID = oid.Hex()
		} else if s, ok := val.StringValueOK(); ok {
			m.ID = s
		}
	}

	// 2. conversationId
	if val, err := raw.LookupErr("conversationId"); err == nil {
		if oid, ok := val.ObjectIDOK(); ok {
			m.ConversationID = oid.Hex()
		} else if s, ok := val.StringValueOK(); ok {
			m.ConversationID = s
		}
	}

	// 3. sender
	if val, err := raw.LookupErr("sender"); err == nil {
		if oid, ok := val.ObjectIDOK(); ok {
			m.Sender = oid.Hex()
		} else if s, ok := val.StringValueOK(); ok {
			m.Sender = s
		}
	}

	// 4. text, mediaUrl, mediaType, mediaSize
	if val, err := raw.LookupErr("text"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			m.Text = s
		}
	}
	if val, err := raw.LookupErr("mediaUrl"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			m.MediaURL = s
		}
	}
	if val, err := raw.LookupErr("mediaType"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			m.MediaType = s
		}
	}
	if val, err := raw.LookupErr("mediaSize"); err == nil {
		if i, ok := val.Int64OK(); ok {
			m.MediaSize = i
		} else if i, ok := val.Int32OK(); ok {
			m.MediaSize = int64(i)
		} else if f, ok := val.DoubleOK(); ok {
			m.MediaSize = int64(f)
		}
	}

	// 5. location
	if val, err := raw.LookupErr("location"); err == nil {
		if doc, ok := val.DocumentOK(); ok {
			var loc MessageLocation
			if err := bson.Unmarshal(doc, &loc); err == nil {
				m.Location = &loc
			}
		}
	}

	// 6. read & readAt
	if val, err := raw.LookupErr("read"); err == nil {
		if b, ok := val.BooleanOK(); ok {
			m.Read = b
		}
	}
	if val, err := raw.LookupErr("readAt"); err == nil {
		if t, ok := val.DateTimeOK(); ok {
			ts := time.UnixMilli(t)
			m.ReadAt = &ts
		} else if t, ok := val.TimeOK(); ok {
			m.ReadAt = &t
		}
	}

	// 7. createdAt & updatedAt
	if val, err := raw.LookupErr("createdAt"); err == nil {
		if t, ok := val.DateTimeOK(); ok {
			m.CreatedAt = time.UnixMilli(t)
		} else if t, ok := val.TimeOK(); ok {
			m.CreatedAt = t
		}
	}
	if val, err := raw.LookupErr("updatedAt"); err == nil {
		if t, ok := val.DateTimeOK(); ok {
			m.UpdatedAt = time.UnixMilli(t)
		} else if t, ok := val.TimeOK(); ok {
			m.UpdatedAt = t
		}
	}

	return nil
}

// MarshalBSON converts Message into BSON, converting IDs to BSON ObjectIDs where valid.
func (m Message) MarshalBSON() ([]byte, error) {
	doc := bson.D{}

	if m.ID != "" {
		if oid, err := bson.ObjectIDFromHex(m.ID); err == nil {
			doc = append(doc, bson.E{Key: "_id", Value: oid})
		} else {
			doc = append(doc, bson.E{Key: "_id", Value: m.ID})
		}
	}

	if m.ConversationID != "" {
		if oid, err := bson.ObjectIDFromHex(m.ConversationID); err == nil {
			doc = append(doc, bson.E{Key: "conversationId", Value: oid})
		} else {
			doc = append(doc, bson.E{Key: "conversationId", Value: m.ConversationID})
		}
	}

	if m.Sender != "" {
		if oid, err := bson.ObjectIDFromHex(m.Sender); err == nil {
			doc = append(doc, bson.E{Key: "sender", Value: oid})
		} else {
			doc = append(doc, bson.E{Key: "sender", Value: m.Sender})
		}
	}

	doc = append(doc, bson.E{Key: "text", Value: m.Text})
	if m.MediaURL != "" {
		doc = append(doc, bson.E{Key: "mediaUrl", Value: m.MediaURL})
	}
	mediaType := m.MediaType
	if mediaType == "" {
		mediaType = "none"
	}
	doc = append(doc, bson.E{Key: "mediaType", Value: mediaType})
	doc = append(doc, bson.E{Key: "mediaSize", Value: m.MediaSize})

	if m.Location != nil {
		doc = append(doc, bson.E{Key: "location", Value: m.Location})
	}

	doc = append(doc, bson.E{Key: "read", Value: m.Read})
	if m.ReadAt != nil && !m.ReadAt.IsZero() {
		doc = append(doc, bson.E{Key: "readAt", Value: m.ReadAt})
	}
	if !m.CreatedAt.IsZero() {
		doc = append(doc, bson.E{Key: "createdAt", Value: m.CreatedAt})
	}
	if !m.UpdatedAt.IsZero() {
		doc = append(doc, bson.E{Key: "updatedAt", Value: m.UpdatedAt})
	}

	return bson.Marshal(doc)
}

// MessageResponse represents a message with populated sender returned to frontend clients.
type MessageResponse struct {
	ID             string           `json:"id"`
	IDHex          string           `json:"_id"`
	ConversationID string           `json:"conversationId"`
	Sender         ChatParticipant  `json:"sender"`
	Text           string           `json:"text"`
	MediaURL       string           `json:"mediaUrl,omitempty"`
	MediaType      string           `json:"mediaType"`
	MediaSize      int64            `json:"mediaSize"`
	Location       *MessageLocation `json:"location,omitempty"`
	Read           bool             `json:"read"`
	ReadAt         *time.Time       `json:"readAt,omitempty"`
	CreatedAt      time.Time        `json:"createdAt"`
	UpdatedAt      time.Time        `json:"updatedAt,omitempty"`
}

// MarshalJSON guarantees dual "id" and "_id" in MessageResponse.
func (mr MessageResponse) MarshalJSON() ([]byte, error) {
	type msgRespShadow struct {
		ID             string           `json:"id"`
		IDHex          string           `json:"_id"`
		ConversationID string           `json:"conversationId"`
		Sender         ChatParticipant  `json:"sender"`
		Text           string           `json:"text"`
		MediaURL       string           `json:"mediaUrl,omitempty"`
		MediaType      string           `json:"mediaType"`
		MediaSize      int64            `json:"mediaSize"`
		Location       *MessageLocation `json:"location,omitempty"`
		Read           bool             `json:"read"`
		ReadAt         *time.Time       `json:"readAt,omitempty"`
		CreatedAt      time.Time        `json:"createdAt"`
		UpdatedAt      time.Time        `json:"updatedAt,omitempty"`
	}

	mediaType := mr.MediaType
	if mediaType == "" {
		mediaType = "none"
	}

	return json.Marshal(msgRespShadow{
		ID:             mr.ID,
		IDHex:          mr.ID,
		ConversationID: mr.ConversationID,
		Sender:         mr.Sender,
		Text:           mr.Text,
		MediaURL:       mr.MediaURL,
		MediaType:      mediaType,
		MediaSize:      mr.MediaSize,
		Location:       mr.Location,
		Read:           mr.Read,
		ReadAt:         mr.ReadAt,
		CreatedAt:      mr.CreatedAt,
		UpdatedAt:      mr.UpdatedAt,
	})
}
