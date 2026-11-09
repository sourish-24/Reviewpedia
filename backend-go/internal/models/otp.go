package models

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	OtpPurposeSignup         = "signup"
	OtpPurposeEmailUpdate    = "email_update"
	OtpPurposeForgotPassword = "forgot_password"
)

// EmailOtp represents an OTP record in the MongoDB `emailotps` collection.
type EmailOtp struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id,omitempty"`
	Email     string        `bson:"email" json:"email"`
	OTP       string        `bson:"otp" json:"otp"`
	Purpose   string        `bson:"purpose" json:"purpose"`
	Attempts  int           `bson:"attempts" json:"attempts"`
	CreatedAt time.Time     `bson:"createdAt" json:"createdAt"`
}
