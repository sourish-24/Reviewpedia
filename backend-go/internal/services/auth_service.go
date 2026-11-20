package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"golang.org/x/crypto/bcrypt"

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/models"
)

// Claims represents the JWT claims used by Reviewpedia.
type Claims struct {
	UserID          string `json:"userId"`
	ID              string `json:"id"`
	Username        string `json:"username"`
	Email           string `json:"email"`
	Role            string `json:"role"`
	ProfilePic      string `json:"profilePic,omitempty"`
	TotalMediaBytes int64  `json:"totalMediaBytes"`
	jwt.RegisteredClaims
}

// GenerateOTP produces a cryptographically secure 6-digit numeric string.
func GenerateOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", fmt.Errorf("failed to generate random otp: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()+100000), nil
}

// HashPassword hashes a raw password using bcrypt with default cost.
func HashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("failed to hash password: %w", err)
	}
	return string(bytes), nil
}

// ComparePassword compares a bcrypt hash with a plaintext password.
func ComparePassword(hash, password string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

// GenerateToken creates a signed JWT for the user valid for 7 days.
func GenerateToken(user *models.User, jwtSecret string) (string, error) {
	if jwtSecret == "" {
		return "", errors.New("jwtSecret is empty")
	}

	userId := user.ID.Hex()
	claims := &Claims{
		UserID:          userId,
		ID:              userId,
		Username:        user.Username,
		Email:           user.Email,
		Role:            user.Role,
		ProfilePic:      user.ProfilePic,
		TotalMediaBytes: user.TotalMediaBytes,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(7 * 24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Subject:   userId,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(jwtSecret))
	if err != nil {
		return "", fmt.Errorf("failed to sign jwt: %w", err)
	}
	return tokenString, nil
}

// ValidateToken parses and validates a signed JWT token string.
func ValidateToken(tokenString, jwtSecret string) (*Claims, error) {
	if jwtSecret == "" {
		return nil, errors.New("jwtSecret is empty")
	}

	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(jwtSecret), nil
	})

	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token claims")
	}

	// Backfill UserID/ID if missing from claims
	if claims.UserID == "" && claims.ID != "" {
		claims.UserID = claims.ID
	} else if claims.ID == "" && claims.UserID != "" {
		claims.ID = claims.UserID
	}

	return claims, nil
}

// ProfileUpdateRequest represents fields accepted when updating a profile.
type ProfileUpdateRequest struct {
	Username   string `json:"username"`
	Email      string `json:"email"`
	OTP        string `json:"otp"`
	ProfilePic string `json:"profilePic"`
}

// AuthService encapsulates authentication, user management, and OTP operations.
type AuthService struct {
	db          *mongo.Database
	cfg         *config.Config
	emailSvc    EmailService
	mediaSvc    *MediaService
	userCol     *mongo.Collection
	otpCol      *mongo.Collection
	reviewCol   *mongo.Collection
	commentCol  *mongo.Collection
	snippetCol  *mongo.Collection
	convoCol    *mongo.Collection
	messageCol  *mongo.Collection
}

// NewAuthService constructs an AuthService instance.
func NewAuthService(db *mongo.Database, cfg *config.Config, emailSvc EmailService) *AuthService {
	if emailSvc == nil {
		emailSvc = NewResendEmailService(cfg.ResendAPIKey, cfg.ResendFromEmail)
	}
	return &AuthService{
		db:         db,
		cfg:        cfg,
		emailSvc:   emailSvc,
		userCol:    db.Collection("users"),
		otpCol:     db.Collection("emailotps"),
		reviewCol:  db.Collection("reviews"),
		commentCol: db.Collection("comments"),
		snippetCol: db.Collection("snippets"),
		convoCol:   db.Collection("conversations"),
		messageCol: db.Collection("messages"),
	}
}

// DB returns the underlying MongoDB database handle.
func (s *AuthService) DB() *mongo.Database {
	return s.db
}

// SetMediaService attaches an optional MediaService for cascading Cloudinary cleanup on account deletion.
func (s *AuthService) SetMediaService(mediaSvc *MediaService) {
	s.mediaSvc = mediaSvc
}

// Config returns the associated application configuration.
func (s *AuthService) Config() *config.Config {
	return s.cfg
}

// GetOtpRecord fetches an OTP record by email and purpose (useful for testing).
func (s *AuthService) GetOtpRecord(ctx context.Context, email, purpose string) (*models.EmailOtp, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	var rec models.EmailOtp
	err := s.otpCol.FindOne(ctx, bson.M{"email": cleanEmail, "purpose": purpose}).Decode(&rec)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// VerifyAndConsumeOtp validates an OTP for an email and purpose.
// If valid, deletes the OTP record so it cannot be reused.
func (s *AuthService) VerifyAndConsumeOtp(ctx context.Context, email, otp, purpose string) error {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	cleanOtp := strings.TrimSpace(otp)

	var record models.EmailOtp
	err := s.otpCol.FindOne(ctx, bson.M{"email": cleanEmail, "purpose": purpose}).Decode(&record)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return errors.New("Verification code expired or not found. Please request a new code.")
		}
		return fmt.Errorf("failed to find otp record: %w", err)
	}

	if record.Attempts >= 5 {
		_, _ = s.otpCol.DeleteOne(ctx, bson.M{"_id": record.ID})
		return errors.New("Too many incorrect attempts. Please request a new code.")
	}

	if record.OTP != cleanOtp {
		_, _ = s.otpCol.UpdateOne(ctx, bson.M{"_id": record.ID}, bson.M{"$inc": bson.M{"attempts": 1}})
		return errors.New("Invalid verification code. Please check your email and try again.")
	}

	// Code matched! Delete record to prevent replay
	_, err = s.otpCol.DeleteOne(ctx, bson.M{"_id": record.ID})
	if err != nil {
		return fmt.Errorf("failed to consume otp: %w", err)
	}

	return nil
}

// SendSignupOtp generates and dispatches an OTP for new registration.
func (s *AuthService) SendSignupOtp(ctx context.Context, email, username string) error {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	cleanUsername := strings.TrimSpace(username)

	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		return errors.New("A valid email address is required")
	}
	if len(cleanUsername) < 2 {
		return errors.New("Username must be at least 2 characters")
	}

	// Check if email already registered
	count, err := s.userCol.CountDocuments(ctx, bson.M{"email": cleanEmail})
	if err != nil {
		return fmt.Errorf("failed checking email: %w", err)
	}
	if count > 0 {
		return errors.New("An account with this email already exists")
	}

	// Check if username already taken
	count, err = s.userCol.CountDocuments(ctx, bson.M{"username": cleanUsername})
	if err != nil {
		return fmt.Errorf("failed checking username: %w", err)
	}
	if count > 0 {
		return errors.New("Username is already taken")
	}

	otp, err := GenerateOTP()
	if err != nil {
		return err
	}

	opts := options.UpdateOne().SetUpsert(true)
	filter := bson.M{"email": cleanEmail, "purpose": models.OtpPurposeSignup}
	update := bson.M{
		"$set": bson.M{
			"otp":       otp,
			"attempts":  0,
			"createdAt": time.Now(),
		},
	}
	_, err = s.otpCol.UpdateOne(ctx, filter, update, opts)
	if err != nil {
		return fmt.Errorf("failed saving signup otp: %w", err)
	}

	return s.emailSvc.SendOtpEmail(cleanEmail, otp, models.OtpPurposeSignup, cleanUsername)
}

// Register verifies the OTP and creates a new user account.
func (s *AuthService) Register(ctx context.Context, username, email, password, otp string) (*models.User, string, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	cleanUsername := strings.TrimSpace(username)

	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		return nil, "", errors.New("A valid email address is required")
	}
	if len(cleanUsername) < 2 {
		return nil, "", errors.New("Username must be at least 2 characters")
	}
	if len(password) < 6 {
		return nil, "", errors.New("Password must be at least 6 characters long")
	}
	if otp == "" {
		return nil, "", errors.New("Email verification code is required")
	}

	// Verify & consume OTP
	if err := s.VerifyAndConsumeOtp(ctx, cleanEmail, otp, models.OtpPurposeSignup); err != nil {
		return nil, "", err
	}

	// Check for duplicates
	count, err := s.userCol.CountDocuments(ctx, bson.M{
		"$or": []bson.M{
			{"email": cleanEmail},
			{"username": cleanUsername},
		},
	})
	if err != nil {
		return nil, "", fmt.Errorf("failed checking existing user: %w", err)
	}
	if count > 0 {
		return nil, "", errors.New("User already exists with this email or username")
	}

	hashedPassword, err := HashPassword(password)
	if err != nil {
		return nil, "", err
	}

	now := time.Now()
	newUser := models.User{
		ID:              bson.NewObjectID(),
		Username:        cleanUsername,
		Email:           cleanEmail,
		Password:        hashedPassword,
		Role:            models.RoleUser,
		ProfilePic:      "",
		TotalMediaBytes: 0,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	_, err = s.userCol.InsertOne(ctx, newUser)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create user: %w", err)
	}

	token, err := GenerateToken(&newUser, s.cfg.JWTSecret)
	if err != nil {
		return nil, "", err
	}

	return &newUser, token, nil
}

// Login verifies user credentials and returns the user object and a JWT token.
func (s *AuthService) Login(ctx context.Context, email, password string) (*models.User, string, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if cleanEmail == "" || password == "" {
		return nil, "", errors.New("Invalid credentials")
	}

	var user models.User
	err := s.userCol.FindOne(ctx, bson.M{"email": cleanEmail}).Decode(&user)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, "", errors.New("Invalid credentials")
		}
		return nil, "", fmt.Errorf("database query error: %w", err)
	}

	if !ComparePassword(user.Password, password) {
		return nil, "", errors.New("Invalid credentials")
	}

	if user.IsBanned {
		msg := "Your account has been banned."
		if strings.TrimSpace(user.BanReason) != "" {
			msg += " Reason: " + strings.TrimSpace(user.BanReason)
		}
		return nil, "", errors.New(msg)
	}

	token, err := GenerateToken(&user, s.cfg.JWTSecret)
	if err != nil {
		return nil, "", err
	}

	return &user, token, nil
}

// SendEmailUpdateOtp generates and sends an OTP to verify a new email address.
func (s *AuthService) SendEmailUpdateOtp(ctx context.Context, userId, newEmail string) error {
	cleanNewEmail := strings.ToLower(strings.TrimSpace(newEmail))
	if cleanNewEmail == "" || !strings.Contains(cleanNewEmail, "@") {
		return errors.New("A valid new email address is required")
	}

	user, err := s.GetUserByID(ctx, userId)
	if err != nil {
		return err
	}

	if strings.ToLower(user.Email) == cleanNewEmail {
		return errors.New("This is already your current email address")
	}

	count, err := s.userCol.CountDocuments(ctx, bson.M{"email": cleanNewEmail})
	if err != nil {
		return fmt.Errorf("failed checking new email: %w", err)
	}
	if count > 0 {
		return errors.New("This email is already in use by another account")
	}

	otp, err := GenerateOTP()
	if err != nil {
		return err
	}

	opts := options.UpdateOne().SetUpsert(true)
	filter := bson.M{"email": cleanNewEmail, "purpose": models.OtpPurposeEmailUpdate}
	update := bson.M{
		"$set": bson.M{
			"otp":       otp,
			"attempts":  0,
			"createdAt": time.Now(),
		},
	}
	_, err = s.otpCol.UpdateOne(ctx, filter, update, opts)
	if err != nil {
		return fmt.Errorf("failed saving email update otp: %w", err)
	}

	return s.emailSvc.SendOtpEmail(cleanNewEmail, otp, models.OtpPurposeEmailUpdate, user.Username)
}

// UpdateProfile updates user profile information and cascades username changes.
func (s *AuthService) UpdateProfile(ctx context.Context, userId string, update ProfileUpdateRequest) (*models.User, string, error) {
	user, err := s.GetUserByID(ctx, userId)
	if err != nil {
		return nil, "", err
	}

	oldUsername := user.Username

	// Handle username change
	if update.Username != "" && update.Username != user.Username {
		cleanUsername := strings.TrimSpace(update.Username)
		count, err := s.userCol.CountDocuments(ctx, bson.M{"username": cleanUsername})
		if err != nil {
			return nil, "", fmt.Errorf("failed checking username uniqueness: %w", err)
		}
		if count > 0 {
			return nil, "", errors.New("Username already taken")
		}
		user.Username = cleanUsername

		// Cascade username update to user's existing reviews
		_, _ = s.reviewCol.UpdateMany(
			ctx,
			bson.M{
				"$or": []bson.M{
					{"user.id": user.ID.Hex()},
					{"user.id": user.ID},
					{"user.name": oldUsername},
				},
			},
			bson.M{"$set": bson.M{"user.name": cleanUsername}},
		)
	}

	// Handle email change
	if update.Email != "" && strings.ToLower(strings.TrimSpace(update.Email)) != strings.ToLower(user.Email) {
		cleanNewEmail := strings.ToLower(strings.TrimSpace(update.Email))
		if update.OTP == "" {
			return nil, "", errors.New("Verification code is required to update your email address")
		}

		if err := s.VerifyAndConsumeOtp(ctx, cleanNewEmail, update.OTP, models.OtpPurposeEmailUpdate); err != nil {
			return nil, "", err
		}

		count, err := s.userCol.CountDocuments(ctx, bson.M{"email": cleanNewEmail})
		if err != nil {
			return nil, "", fmt.Errorf("failed checking email uniqueness: %w", err)
		}
		if count > 0 {
			return nil, "", errors.New("Email already taken")
		}
		user.Email = cleanNewEmail
	}

	// Handle profile picture
	if update.ProfilePic != "" {
		user.ProfilePic = update.ProfilePic
	}

	user.UpdatedAt = time.Now()

	filter := bson.M{"_id": user.ID}
	updateBson := bson.M{
		"$set": bson.M{
			"username":   user.Username,
			"email":      user.Email,
			"profilePic": user.ProfilePic,
			"updatedAt":  user.UpdatedAt,
		},
	}
	_, err = s.userCol.UpdateOne(ctx, filter, updateBson)
	if err != nil {
		return nil, "", fmt.Errorf("failed updating user profile: %w", err)
	}

	token, err := GenerateToken(user, s.cfg.JWTSecret)
	if err != nil {
		return nil, "", err
	}

	return user, token, nil
}

// SendForgotPasswordOtp sends a password reset OTP if the email exists.
func (s *AuthService) SendForgotPasswordOtp(ctx context.Context, email string) error {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		return errors.New("A valid email address is required")
	}

	var user models.User
	err := s.userCol.FindOne(ctx, bson.M{"email": cleanEmail}).Decode(&user)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return errors.New("No account found with this email address")
		}
		return fmt.Errorf("database query error: %w", err)
	}

	if user.IsBanned {
		return errors.New("Your account has been banned")
	}

	otp, err := GenerateOTP()
	if err != nil {
		return err
	}

	opts := options.UpdateOne().SetUpsert(true)
	filter := bson.M{"email": cleanEmail, "purpose": models.OtpPurposeForgotPassword}
	update := bson.M{
		"$set": bson.M{
			"otp":       otp,
			"attempts":  0,
			"createdAt": time.Now(),
		},
	}
	_, err = s.otpCol.UpdateOne(ctx, filter, update, opts)
	if err != nil {
		return fmt.Errorf("failed saving forgot password otp: %w", err)
	}

	return s.emailSvc.SendOtpEmail(cleanEmail, otp, models.OtpPurposeForgotPassword, user.Username)
}

// ResetPassword verifies the OTP and sets a new password.
func (s *AuthService) ResetPassword(ctx context.Context, email, otp, newPassword string) (*models.User, string, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		return nil, "", errors.New("A valid email address is required")
	}
	if otp == "" {
		return nil, "", errors.New("Verification code is required")
	}
	if len(newPassword) < 6 {
		return nil, "", errors.New("New password must be at least 6 characters long")
	}

	if err := s.VerifyAndConsumeOtp(ctx, cleanEmail, otp, models.OtpPurposeForgotPassword); err != nil {
		return nil, "", err
	}

	var user models.User
	err := s.userCol.FindOne(ctx, bson.M{"email": cleanEmail}).Decode(&user)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, "", errors.New("No account found with this email address")
		}
		return nil, "", fmt.Errorf("database query error: %w", err)
	}

	if user.IsBanned {
		return nil, "", errors.New("Your account has been banned")
	}

	hashedPassword, err := HashPassword(newPassword)
	if err != nil {
		return nil, "", err
	}

	now := time.Now()
	user.Password = hashedPassword
	user.UpdatedAt = now

	_, err = s.userCol.UpdateOne(ctx, bson.M{"_id": user.ID}, bson.M{
		"$set": bson.M{
			"password":  hashedPassword,
			"updatedAt": now,
		},
	})
	if err != nil {
		return nil, "", fmt.Errorf("failed to update password: %w", err)
	}

	token, err := GenerateToken(&user, s.cfg.JWTSecret)
	if err != nil {
		return nil, "", err
	}

	return &user, token, nil
}

// DeleteAccount validates email confirmation for self-deletion and cascades deletion across user data.
func (s *AuthService) DeleteAccount(ctx context.Context, userId, confirmEmail string) error {
	user, err := s.GetUserByID(ctx, userId)
	if err != nil {
		return err
	}

	cleanConfirmEmail := strings.ToLower(strings.TrimSpace(confirmEmail))
	if cleanConfirmEmail != strings.ToLower(user.Email) {
		return errors.New("Email address does not match")
	}

	return s.deleteUserCascade(ctx, user)
}

// DeleteUserByID removes a user and all associated data directly (used by admin user deletion).
func (s *AuthService) DeleteUserByID(ctx context.Context, userId string) error {
	user, err := s.GetUserByID(ctx, userId)
	if err != nil {
		return err
	}
	return s.deleteUserCascade(ctx, user)
}

// deleteUserCascade removes reviews, snippets, comments, chats, OTPs, and media owned by the given user.
func (s *AuthService) deleteUserCascade(ctx context.Context, user *models.User) error {
	userIDFilter := bson.M{
		"$or": []bson.M{
			{"user.id": user.ID.Hex()},
			{"user.id": user.ID},
		},
	}

	var mediaToDelete []models.MediaItem

	// 1. Collect media from reviews authored by the user, then delete reviews
	if revCur, err := s.reviewCol.Find(ctx, userIDFilter); err == nil && revCur != nil {
		var userReviews []models.Review
		if err := revCur.All(ctx, &userReviews); err == nil {
			for _, r := range userReviews {
				mediaToDelete = append(mediaToDelete, r.ReviewContent.Media...)
			}
		}
		revCur.Close(ctx)
	}
	_, _ = s.reviewCol.DeleteMany(ctx, userIDFilter)

	// 2. Delete user's comments on reviews and embedded comments on snippets
	if s.commentCol != nil {
		_, _ = s.commentCol.DeleteMany(ctx, userIDFilter)
	}
	if s.snippetCol != nil {
		if snipCur, err := s.snippetCol.Find(ctx, userIDFilter); err == nil && snipCur != nil {
			var userSnippets []models.Snippet
			if err := snipCur.All(ctx, &userSnippets); err == nil {
				for _, sn := range userSnippets {
					if sn.VideoURL != "" {
						mediaToDelete = append(mediaToDelete, models.MediaItem{Type: "video", URL: sn.VideoURL})
					}
					if sn.ThumbnailURL != "" {
						mediaToDelete = append(mediaToDelete, models.MediaItem{Type: "image", URL: sn.ThumbnailURL})
					}
				}
			}
			snipCur.Close(ctx)
		}
		_, _ = s.snippetCol.DeleteMany(ctx, userIDFilter)
		_, _ = s.snippetCol.UpdateMany(ctx, bson.M{}, bson.M{
			"$pull": bson.M{
				"comments": bson.M{
					"user.id": bson.M{"$in": []interface{}{user.ID.Hex(), user.ID}},
				},
			},
		})
	}

	// 3. Find and delete user conversations and their messages
	cur, err := s.convoCol.Find(ctx, bson.M{"participants": bson.M{"$in": []interface{}{user.ID.Hex(), user.ID}}})
	if err == nil && cur != nil {
		type convoDoc struct {
			ID bson.ObjectID `bson:"_id"`
		}
		var convos []convoDoc
		_ = cur.All(ctx, &convos)
		if len(convos) > 0 {
			var convoIDs []bson.ObjectID
			for _, c := range convos {
				convoIDs = append(convoIDs, c.ID)
			}
			_, _ = s.messageCol.DeleteMany(ctx, bson.M{
				"$or": []bson.M{
					{"conversationId": bson.M{"$in": convoIDs}},
					{"sender": user.ID.Hex()},
					{"sender": user.ID},
				},
			})
			_, _ = s.convoCol.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": convoIDs}})
		}
	}

	// 4. Clean up any pending OTPs for this email
	if s.otpCol != nil && user.Email != "" {
		_, _ = s.otpCol.DeleteMany(ctx, bson.M{"email": strings.ToLower(strings.TrimSpace(user.Email))})
	}

	// 5. Delete user document
	_, err = s.userCol.DeleteOne(ctx, bson.M{"_id": user.ID})
	if err != nil {
		return fmt.Errorf("failed deleting user document: %w", err)
	}

	if s.mediaSvc != nil && len(mediaToDelete) > 0 {
		go s.mediaSvc.DeleteMediaParallel(context.Background(), mediaToDelete)
	}

	return nil
}

// GetUserByUsername retrieves a user by their unique username.
func (s *AuthService) GetUserByUsername(ctx context.Context, username string) (*models.User, error) {
	cleanUsername := strings.TrimSpace(username)
	var user models.User
	err := s.userCol.FindOne(ctx, bson.M{"username": cleanUsername}).Decode(&user)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, errors.New("User not found")
		}
		return nil, fmt.Errorf("database query error: %w", err)
	}
	return &user, nil
}

// GetUserByID retrieves a user by ObjectID or string representation.
func (s *AuthService) GetUserByID(ctx context.Context, userId string) (*models.User, error) {
	cleanId := strings.TrimSpace(userId)
	oid, err := bson.ObjectIDFromHex(cleanId)
	var filter bson.M
	if err == nil {
		filter = bson.M{"_id": oid}
	} else {
		filter = bson.M{"_id": cleanId}
	}

	var user models.User
	err = s.userCol.FindOne(ctx, filter).Decode(&user)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, errors.New("User not found")
		}
		return nil, fmt.Errorf("database query error: %w", err)
	}
	return &user, nil
}
