package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// CommentUser represents the author of a comment.
type CommentUser struct {
	ID         string `bson:"id,omitempty" json:"id"`
	Name       string `bson:"name" json:"name"`
	ProfilePic string `bson:"profilePic,omitempty" json:"profilePic"`
	Role       string `bson:"role,omitempty" json:"role,omitempty"`
}

// UnmarshalBSON safely decodes CommentUser when user.id is either a BSON ObjectID or string.
func (u *CommentUser) UnmarshalBSON(data []byte) error {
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

// MarshalBSON encodes CommentUser, preserving ObjectID type if ID is a valid hex string.
func (u CommentUser) MarshalBSON() ([]byte, error) {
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

// Comment represents a user comment or nested reply on a review.
type Comment struct {
	ID        bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	ReviewID  bson.ObjectID  `bson:"reviewId" json:"reviewId"`
	ParentID  *bson.ObjectID `bson:"parentId,omitempty" json:"parentId"`
	User      CommentUser    `bson:"user" json:"user"`
	Text      string         `bson:"text" json:"text"`
	Likes     []string       `bson:"likes" json:"likes"`
	CreatedAt time.Time      `bson:"createdAt,omitempty" json:"createdAt,omitempty"`
	UpdatedAt time.Time      `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`
}

// MarshalJSON guarantees dual "id" and "_id" as well as stringified hex ObjectIDs.
func (c Comment) MarshalJSON() ([]byte, error) {
	type commentShadow struct {
		ID        string      `json:"id"`
		IDHex     string      `json:"_id"`
		ReviewID  string      `json:"reviewId"`
		ParentID  *string     `json:"parentId"`
		User      CommentUser `json:"user"`
		Text      string      `json:"text"`
		Likes     []string    `json:"likes"`
		CreatedAt time.Time   `json:"createdAt"`
		UpdatedAt time.Time   `json:"updatedAt"`
	}

	hex := c.ID.Hex()
	reviewHex := c.ReviewID.Hex()
	var parentHex *string
	if c.ParentID != nil && !c.ParentID.IsZero() {
		h := c.ParentID.Hex()
		parentHex = &h
	}

	likes := c.Likes
	if likes == nil {
		likes = []string{}
	}

	return json.Marshal(commentShadow{
		ID:        hex,
		IDHex:     hex,
		ReviewID:  reviewHex,
		ParentID:  parentHex,
		User:      c.User,
		Text:      c.Text,
		Likes:     likes,
		CreatedAt: c.CreatedAt,
		UpdatedAt: c.UpdatedAt,
	})
}

// UnmarshalJSON handles both stringified hex IDs and nested object representations.
func (c *Comment) UnmarshalJSON(data []byte) error {
	type commentShadow struct {
		ID        interface{} `json:"id"`
		IDHex     interface{} `json:"_id"`
		ReviewID  interface{} `json:"reviewId"`
		ParentID  interface{} `json:"parentId"`
		User      CommentUser `json:"user"`
		Text      string      `json:"text"`
		Likes     []string    `json:"likes"`
		CreatedAt time.Time   `json:"createdAt"`
		UpdatedAt time.Time   `json:"updatedAt"`
	}

	var s commentShadow
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}

	c.User = s.User
	c.Text = s.Text
	c.Likes = s.Likes
	if c.Likes == nil {
		c.Likes = []string{}
	}
	c.CreatedAt = s.CreatedAt
	c.UpdatedAt = s.UpdatedAt

	idStr := ""
	if str, ok := s.ID.(string); ok && str != "" {
		idStr = str
	}
	if idStr == "" {
		if str, ok := s.IDHex.(string); ok && str != "" {
			idStr = str
		}
	}
	if idStr != "" {
		if oid, err := bson.ObjectIDFromHex(idStr); err == nil {
			c.ID = oid
		}
	}

	if revStr, ok := s.ReviewID.(string); ok && revStr != "" {
		if oid, err := bson.ObjectIDFromHex(revStr); err == nil {
			c.ReviewID = oid
		}
	}

	if parentStr, ok := s.ParentID.(string); ok && parentStr != "" {
		if oid, err := bson.ObjectIDFromHex(parentStr); err == nil {
			c.ParentID = &oid
		}
	}

	return nil
}
