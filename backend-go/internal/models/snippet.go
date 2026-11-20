package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SnippetProduct represents product information attached to a snippet.
type SnippetProduct struct {
	Name         string  `bson:"name" json:"name"`
	Brand        string  `bson:"brand,omitempty" json:"brand"`
	Category     string  `bson:"category,omitempty" json:"category"`
	Rating       float64 `bson:"rating" json:"rating"`
	PurchaseLink string  `bson:"purchaseLink,omitempty" json:"purchaseLink"`
}

// SnippetUser represents the author of a snippet or comment.
type SnippetUser struct {
	ID         string `bson:"id,omitempty" json:"id"`
	Name       string `bson:"name,omitempty" json:"name"`
	ProfilePic string `bson:"profilePic,omitempty" json:"profilePic"`
	Role       string `bson:"role,omitempty" json:"role,omitempty"`
}

// UnmarshalBSON safely decodes SnippetUser when user.id is either a BSON ObjectID or string.
func (u *SnippetUser) UnmarshalBSON(data []byte) error {
	var raw bson.Raw
	if err := bson.Unmarshal(data, &raw); err != nil {
		return err
	}

	if val, err := raw.LookupErr("name"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			u.Name = s
		}
	}
	if val, err := raw.LookupErr("profilePic"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			u.ProfilePic = s
		}
	}
	if val, err := raw.LookupErr("role"); err == nil {
		if s, ok := val.StringValueOK(); ok {
			u.Role = s
		}
	}
	if val, err := raw.LookupErr("id"); err == nil {
		if oid, ok := val.ObjectIDOK(); ok {
			u.ID = oid.Hex()
		} else if s, ok := val.StringValueOK(); ok {
			u.ID = s
		}
	}
	return nil
}

// MarshalBSON encodes SnippetUser, preserving ObjectID type if ID is a valid hex string.
func (u SnippetUser) MarshalBSON() ([]byte, error) {
	doc := bson.D{}
	if u.ID != "" {
		if oid, err := bson.ObjectIDFromHex(u.ID); err == nil {
			doc = append(doc, bson.E{Key: "id", Value: oid})
		} else {
			doc = append(doc, bson.E{Key: "id", Value: u.ID})
		}
	}
	if u.Name != "" {
		doc = append(doc, bson.E{Key: "name", Value: u.Name})
	}
	if u.ProfilePic != "" {
		doc = append(doc, bson.E{Key: "profilePic", Value: u.ProfilePic})
	}
	if u.Role != "" {
		doc = append(doc, bson.E{Key: "role", Value: u.Role})
	}
	return bson.Marshal(doc)
}

// SnippetComment represents an embedded comment on a snippet.
type SnippetComment struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id"`
	User      SnippetUser   `bson:"user" json:"user"`
	Text      string        `bson:"text" json:"text"`
	ParentID  *string       `bson:"parentId,omitempty" json:"parentId"`
	Likes     []string      `bson:"likes" json:"likes"`
	CreatedAt time.Time     `bson:"createdAt,omitempty" json:"createdAt,omitempty"`
}

// MarshalJSON guarantees dual "id" and "_id", formatted parentId, and non-nil likes array.
func (c SnippetComment) MarshalJSON() ([]byte, error) {
	type commentShadow struct {
		ID        string      `json:"id"`
		IDHex     string      `json:"_id"`
		User      SnippetUser `json:"user"`
		Text      string      `json:"text"`
		ParentID  *string     `json:"parentId"`
		Likes     []string    `json:"likes"`
		CreatedAt time.Time   `json:"createdAt"`
	}

	hex := c.ID.Hex()
	likes := c.Likes
	if likes == nil {
		likes = []string{}
	}

	return json.Marshal(commentShadow{
		ID:        hex,
		IDHex:     hex,
		User:      c.User,
		Text:      c.Text,
		ParentID:  c.ParentID,
		Likes:     likes,
		CreatedAt: c.CreatedAt,
	})
}

// Snippet represents a short-form video product review document in MongoDB.
type Snippet struct {
	ID           bson.ObjectID    `bson:"_id,omitempty" json:"id"`
	VideoURL     string           `bson:"videoUrl" json:"videoUrl"`
	ThumbnailURL string           `bson:"thumbnailUrl,omitempty" json:"thumbnailUrl"`
	Duration     float64          `bson:"duration" json:"duration"`
	VideoSize    int64            `bson:"videoSize,omitempty" json:"videoSize,omitempty"`
	Product      SnippetProduct   `bson:"product" json:"product"`
	Caption      string           `bson:"caption" json:"caption"`
	User         SnippetUser      `bson:"user" json:"user"`
	Likes        []string         `bson:"likes" json:"likes"`
	Views        int64            `bson:"views" json:"views"`
	Comments     []SnippetComment `bson:"comments" json:"comments"`
	CreatedAt    time.Time        `bson:"createdAt,omitempty" json:"createdAt,omitempty"`
	UpdatedAt    time.Time        `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`

	// Virtual / computed response fields
	LikesCount    int  `bson:"-" json:"likesCount"`
	IsLiked       bool `bson:"-" json:"isLiked"`
	CommentsCount int  `bson:"-" json:"commentsCount"`
}

// MarshalJSON ensures dual "_id" and "id" as hex strings and non-nil slice fields.
func (s Snippet) MarshalJSON() ([]byte, error) {
	type snippetShadow struct {
		ID            string           `json:"id"`
		IDHex         string           `json:"_id"`
		VideoURL      string           `json:"videoUrl"`
		ThumbnailURL  string           `json:"thumbnailUrl"`
		Duration      float64          `json:"duration"`
		VideoSize     int64            `json:"videoSize,omitempty"`
		Product       SnippetProduct   `json:"product"`
		Caption       string           `json:"caption"`
		User          SnippetUser      `json:"user"`
		Likes         []string         `json:"likes"`
		Views         int64            `json:"views"`
		Comments      []SnippetComment `json:"comments"`
		CreatedAt     time.Time        `json:"createdAt"`
		UpdatedAt     time.Time        `json:"updatedAt"`
		LikesCount    int              `json:"likesCount"`
		IsLiked       bool             `json:"isLiked"`
		CommentsCount int              `json:"commentsCount"`
	}

	hex := s.ID.Hex()
	likes := s.Likes
	if likes == nil {
		likes = []string{}
	}
	comments := s.Comments
	if comments == nil {
		comments = []SnippetComment{}
	}

	return json.Marshal(snippetShadow{
		ID:            hex,
		IDHex:         hex,
		VideoURL:      s.VideoURL,
		ThumbnailURL:  s.ThumbnailURL,
		Duration:      s.Duration,
		VideoSize:     s.VideoSize,
		Product:       s.Product,
		Caption:       s.Caption,
		User:          s.User,
		Likes:         likes,
		Views:         s.Views,
		Comments:      comments,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
		LikesCount:    s.LikesCount,
		IsLiked:       s.IsLiked,
		CommentsCount: s.CommentsCount,
	})
}
