package models

import (
	"encoding/json"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PurchaseMeta represents OpenGraph or scraped link preview metadata.
type PurchaseMeta struct {
	Title       string `bson:"title" json:"title"`
	Description string `bson:"description" json:"description"`
	Image       string `bson:"image" json:"image"`
	SiteName    string `bson:"siteName" json:"siteName"`
	URL         string `bson:"url" json:"url"`
}

// ProductInfo represents product purchase and category attributes.
type ProductInfo struct {
	Name         string       `bson:"name" json:"name"`
	Brand        string       `bson:"brand,omitempty" json:"brand"`
	Category     string       `bson:"category,omitempty" json:"category"`
	PurchaseLink string       `bson:"purchaseLink,omitempty" json:"purchaseLink"`
	PurchaseType string       `bson:"purchaseType,omitempty" json:"purchaseType"`
	PurchaseMeta PurchaseMeta `bson:"purchaseMeta" json:"purchaseMeta"`
}

// MediaItem represents an uploaded image or video attached to a review.
type MediaItem struct {
	Type string `bson:"type" json:"type"`
	URL  string `bson:"url" json:"url"`
	Size int64  `bson:"size" json:"size"`
}

// ReviewContent represents the core text, star rating, and media attachments of a review.
type ReviewContent struct {
	Title  string      `bson:"title,omitempty" json:"title"`
	Text   string      `bson:"text,omitempty" json:"text"`
	Rating float64     `bson:"rating" json:"rating"`
	Media  []MediaItem `bson:"media" json:"media"`
}

// ReviewUser represents the author of a review.
type ReviewUser struct {
	ID         string `bson:"id,omitempty" json:"id"`
	Name       string `bson:"name,omitempty" json:"name"`
	ProfilePic string `bson:"profilePic,omitempty" json:"profilePic"`
	Role       string `bson:"role,omitempty" json:"role,omitempty"`
}

// UnmarshalBSON safely decodes ReviewUser when user.id is either a BSON ObjectID or string.
func (u *ReviewUser) UnmarshalBSON(data []byte) error {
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

// MarshalBSON encodes ReviewUser, preserving ObjectID type if ID is a valid hex string.
func (u ReviewUser) MarshalBSON() ([]byte, error) {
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

// ReviewSource represents the origin platform of the review.
type ReviewSource struct {
	Platform  string `bson:"platform,omitempty" json:"platform"`
	IsScraped bool   `bson:"isScraped" json:"isScraped"`
}

// ReviewLocation represents the geographic and Uber H3 location of the review.
type ReviewLocation struct {
	City    string  `bson:"city,omitempty" json:"city"`
	Lat     float64 `bson:"lat" json:"lat"`
	Lng     float64 `bson:"lng" json:"lng"`
	H3Index string  `bson:"h3Index" json:"h3Index"`
}

// ReviewMetadata stores creation date strings.
type ReviewMetadata struct {
	Date string `bson:"date,omitempty" json:"date"`
}

// ReviewAnalytics contains trust scores, sentiment ratings, and demand signals.
type ReviewAnalytics struct {
	SentimentScore float64 `bson:"sentimentScore" json:"sentimentScore"`
	TrustScore     float64 `bson:"trustScore" json:"trustScore"`
	DemandSignals  float64 `bson:"demandSignals" json:"demandSignals"`
}

// Review represents a product review stored in the MongoDB `reviews` collection.
type Review struct {
	ID            bson.ObjectID   `bson:"_id,omitempty" json:"id"`
	Product       ProductInfo     `bson:"product" json:"product"`
	ReviewContent ReviewContent   `bson:"review" json:"review"`
	User          ReviewUser      `bson:"user" json:"user"`
	Source        ReviewSource    `bson:"source" json:"source"`
	Location      ReviewLocation  `bson:"location" json:"location"`
	Metadata      ReviewMetadata  `bson:"metadata" json:"metadata"`
	Analytics     ReviewAnalytics `bson:"analytics" json:"analytics"`
	Likes         []string        `bson:"likes" json:"likes"`
	CommentsCount int             `bson:"-" json:"commentsCount"`
	CreatedAt     time.Time       `bson:"createdAt,omitempty" json:"createdAt,omitempty"`
	UpdatedAt     time.Time       `bson:"updatedAt,omitempty" json:"updatedAt,omitempty"`
}

// MarshalJSON provides both "id" and "_id" to guarantee full compatibility with web/mobile clients.
func (r Review) MarshalJSON() ([]byte, error) {
	type reviewShadow struct {
		ID            string          `json:"id"`
		IDHex         string          `json:"_id"`
		Product       ProductInfo     `json:"product"`
		Review        ReviewContent   `json:"review"`
		User          ReviewUser      `json:"user"`
		Source        ReviewSource    `json:"source"`
		Location      ReviewLocation  `json:"location"`
		Metadata      ReviewMetadata  `json:"metadata"`
		Analytics     ReviewAnalytics `json:"analytics"`
		Likes         []string        `json:"likes"`
		CommentsCount int             `json:"commentsCount"`
		CreatedAt     *time.Time      `json:"createdAt,omitempty"`
		UpdatedAt     *time.Time      `json:"updatedAt,omitempty"`
	}

	hex := r.ID.Hex()
	likes := r.Likes
	if likes == nil {
		likes = []string{}
	}

	media := r.ReviewContent.Media
	if media == nil {
		media = []MediaItem{}
	}
	content := r.ReviewContent
	content.Media = media

	shadow := reviewShadow{
		ID:            hex,
		IDHex:         hex,
		Product:       r.Product,
		Review:        content,
		User:          r.User,
		Source:        r.Source,
		Location:      r.Location,
		Metadata:      r.Metadata,
		Analytics:     r.Analytics,
		Likes:         likes,
		CommentsCount: r.CommentsCount,
	}

	if !r.CreatedAt.IsZero() {
		shadow.CreatedAt = &r.CreatedAt
	}
	if !r.UpdatedAt.IsZero() {
		shadow.UpdatedAt = &r.UpdatedAt
	}

	return json.Marshal(shadow)
}

// UnmarshalJSON parses review fields and accepts either "id" or "_id" hex strings.
func (r *Review) UnmarshalJSON(data []byte) error {
	type reviewShadow struct {
		ID            interface{}     `json:"id"`
		IDHex         interface{}     `json:"_id"`
		Product       ProductInfo     `json:"product"`
		Review        ReviewContent   `json:"review"`
		User          ReviewUser      `json:"user"`
		Source        ReviewSource    `json:"source"`
		Location      ReviewLocation  `json:"location"`
		Metadata      ReviewMetadata  `json:"metadata"`
		Analytics     ReviewAnalytics `json:"analytics"`
		Likes         []string        `json:"likes"`
		CommentsCount int             `json:"commentsCount"`
		CreatedAt     time.Time       `json:"createdAt"`
		UpdatedAt     time.Time       `json:"updatedAt"`
	}

	var s reviewShadow
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}

	r.Product = s.Product
	r.ReviewContent = s.Review
	r.User = s.User
	r.Source = s.Source
	r.Location = s.Location
	r.Metadata = s.Metadata
	r.Analytics = s.Analytics
	r.Likes = s.Likes
	if r.Likes == nil {
		r.Likes = []string{}
	}
	r.CommentsCount = s.CommentsCount
	r.CreatedAt = s.CreatedAt
	r.UpdatedAt = s.UpdatedAt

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
			r.ID = oid
		}
	}

	return nil
}
