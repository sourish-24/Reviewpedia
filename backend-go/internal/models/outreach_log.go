package models

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OutreachLog tracks prospecting outreach and deal intelligence briefing records.
type OutreachLog struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id"`
	BrandName string        `bson:"brandName" json:"brandName"`
	Email     string        `bson:"email" json:"email"`
	Subject   string        `bson:"subject" json:"subject"`
	Body      string        `bson:"body" json:"body"`
	Status    string        `bson:"status" json:"status"` // "sent", "report_sent", "simulated", "failed"
	Date      time.Time     `bson:"date" json:"date"`
}
