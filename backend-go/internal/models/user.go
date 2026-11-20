package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	RoleUser      = "user"
	RoleModerator = "moderator"
	RoleAdmin     = "admin"
	RoleB2B       = "b2b"
)

// User represents a registered Reviewpedia user account in the MongoDB `users` collection.
type User struct {
	ID              bson.ObjectID `bson:"_id,omitempty" json:"id"`
	Username        string        `bson:"username" json:"username"`
	Email           string        `bson:"email" json:"email"`
	Password        string        `bson:"password" json:"-"`
	Role            string        `bson:"role" json:"role"`
	IsBanned        bool          `bson:"isBanned,omitempty" json:"isBanned"`
	BanReason       string        `bson:"banReason,omitempty" json:"banReason,omitempty"`
	BannedAt        *time.Time    `bson:"bannedAt,omitempty" json:"bannedAt,omitempty"`
	ProfilePic      string        `bson:"profilePic" json:"profilePic"`
	TotalMediaBytes int64         `bson:"totalMediaBytes" json:"totalMediaBytes"`
	CreatedAt       time.Time     `bson:"createdAt" json:"createdAt"`
	UpdatedAt       time.Time     `bson:"updatedAt" json:"updatedAt"`
}

// MarshalJSON provides both "id" and "_id" in JSON to ensure compatibility with all clients.
func (u User) MarshalJSON() ([]byte, error) {
	type userShadow struct {
		ID              string     `json:"id"`
		IDHex           string     `json:"_id"`
		Username        string     `json:"username"`
		Email           string     `json:"email"`
		Role            string     `json:"role"`
		IsBanned        bool       `json:"isBanned"`
		BanReason       string     `json:"banReason,omitempty"`
		BannedAt        *time.Time `json:"bannedAt,omitempty"`
		ProfilePic      string     `json:"profilePic"`
		TotalMediaBytes int64      `json:"totalMediaBytes"`
		CreatedAt       time.Time  `json:"createdAt"`
		UpdatedAt       time.Time  `json:"updatedAt"`
	}
	hex := u.ID.Hex()
	return json.Marshal(userShadow{
		ID:              hex,
		IDHex:           hex,
		Username:        u.Username,
		Email:           u.Email,
		Role:            u.Role,
		IsBanned:        u.IsBanned,
		BanReason:       u.BanReason,
		BannedAt:        u.BannedAt,
		ProfilePic:      u.ProfilePic,
		TotalMediaBytes: u.TotalMediaBytes,
		CreatedAt:       u.CreatedAt,
		UpdatedAt:       u.UpdatedAt,
	})
}

// UnmarshalJSON parses user fields and accepts either "id" or "_id" hex strings.
func (u *User) UnmarshalJSON(data []byte) error {
	type userShadow struct {
		ID              interface{} `json:"id"`
		IDHex           interface{} `json:"_id"`
		Username        string      `json:"username"`
		Email           string      `json:"email"`
		Role            string      `json:"role"`
		IsBanned        bool        `json:"isBanned"`
		BanReason       string      `json:"banReason"`
		BannedAt        *time.Time  `json:"bannedAt"`
		ProfilePic      string      `json:"profilePic"`
		TotalMediaBytes int64       `json:"totalMediaBytes"`
		CreatedAt       time.Time   `json:"createdAt"`
		UpdatedAt       time.Time   `json:"updatedAt"`
	}
	var s userShadow
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	u.Username = s.Username
	u.Email = s.Email
	u.Role = s.Role
	u.IsBanned = s.IsBanned
	u.BanReason = s.BanReason
	u.BannedAt = s.BannedAt
	u.ProfilePic = s.ProfilePic
	u.TotalMediaBytes = s.TotalMediaBytes
	u.CreatedAt = s.CreatedAt
	u.UpdatedAt = s.UpdatedAt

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
			u.ID = oid
		}
	}
	return nil
}
