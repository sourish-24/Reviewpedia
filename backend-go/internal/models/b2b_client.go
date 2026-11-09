package models

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// B2BClient represents an enterprise customer or brand tracking reviews on Reviewpedia.
type B2BClient struct {
	ID                bson.ObjectID `bson:"_id,omitempty" json:"id"`
	ClientID          string        `bson:"client_id" json:"client_id"`
	CompanyName       string        `bson:"companyName" json:"companyName"`
	ContactEmail      string        `bson:"contactEmail" json:"contactEmail"`
	PrimaryCategories []string      `bson:"primaryCategories,omitempty" json:"primaryCategories"`
	PrimaryCities     []string      `bson:"primaryCities,omitempty" json:"primaryCities"`
	SubscriptionTier  string        `bson:"subscriptionTier,omitempty" json:"subscriptionTier"`
	LastLogin         time.Time     `bson:"lastLogin" json:"lastLogin"`
	LastReportSent    *time.Time    `bson:"lastReportSent,omitempty" json:"lastReportSent,omitempty"`
}
