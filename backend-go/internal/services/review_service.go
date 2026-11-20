package services

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/utils"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrUnauthorized = errors.New("unauthorized")
	ErrBadRequest   = errors.New("bad request")
)

// UploadedFile encapsulates a multipart file payload for Cloudinary upload.
type UploadedFile struct {
	Filename    string
	ContentType string
	Data        []byte
	Size        int64
}

// MediaOrderItem dictates the ordering of existing and newly uploaded media.
type MediaOrderItem struct {
	Type string `json:"type"` // "existing" or "new"
	URL  string `json:"url"`
}

// CreateReviewInput carries payloads for review creation.
type CreateReviewInput struct {
	Product       models.ProductInfo     `json:"product"`
	ReviewContent models.ReviewContent   `json:"review"`
	User          models.ReviewUser      `json:"user"`
	Source        models.ReviewSource    `json:"source"`
	Location      models.ReviewLocation  `json:"location"`
	Analytics     models.ReviewAnalytics `json:"analytics"`
}

// UpdateReviewInput carries update payloads including existing media and media ordering.
type UpdateReviewInput struct {
	Product       *models.ProductInfo    `json:"product"`
	ReviewContent *models.ReviewContent  `json:"review"`
	ExistingMedia []models.MediaItem     `json:"existingMedia"`
	MediaOrder    []MediaOrderItem       `json:"mediaOrder"`
}

// LikeResult represents the response payload for like/unlike actions.
type LikeResult struct {
	Success    bool     `json:"success"`
	Likes      []string `json:"likes"`
	LikesCount int      `json:"likesCount"`
	IsLiked    bool     `json:"isLiked"`
}

// AddCommentInput carries input for adding a comment or reply.
type AddCommentInput struct {
	Text     string `json:"text"`
	ParentID string `json:"parentId"`
}

// PurchaseInfoInput carries inputs for updating purchase metadata.
type PurchaseInfoInput struct {
	PurchaseLink *string              `json:"purchaseLink"`
	PurchaseType string               `json:"purchaseType"`
	PurchaseMeta *models.PurchaseMeta `json:"purchaseMeta"`
}

// ReviewService manages review CRUD, comments, likes, H3 indexing, and storage quotas.
type ReviewService struct {
	db           *mongo.Database
	reviewsColl  *mongo.Collection
	usersColl    *mongo.Collection
	commentsColl *mongo.Collection
	mediaSvc     *MediaService
}

// NewReviewService initializes a ReviewService with database collections and media service.
func NewReviewService(db *mongo.Database, mediaSvc *MediaService) *ReviewService {
	return &ReviewService{
		db:           db,
		reviewsColl:  db.Collection("reviews"),
		usersColl:    db.Collection("users"),
		commentsColl: db.Collection("comments"),
		mediaSvc:     mediaSvc,
	}
}

// ReviewsCollection returns the underlying mongo collection for reviews.
func (s *ReviewService) ReviewsCollection() *mongo.Collection {
	return s.reviewsColl
}

// CommentsCollection returns the underlying mongo collection for comments.
func (s *ReviewService) CommentsCollection() *mongo.Collection {
	return s.commentsColl
}

// UsersCollection returns the underlying mongo collection for users.
func (s *ReviewService) UsersCollection() *mongo.Collection {
	return s.usersColl
}

// GetReviews returns all reviews matching search query and/or category filter.
// Guaranteed to return a non-nil flat slice `[]` suitable for root JSON arrays.
func (s *ReviewService) GetReviews(ctx context.Context, search, category string) ([]models.Review, error) {
	filter := bson.M{}

	if strings.TrimSpace(search) != "" {
		filter["$text"] = bson.M{"$search": strings.TrimSpace(search)}
	}

	if trimmedCat := strings.TrimSpace(category); trimmedCat != "" && !strings.EqualFold(trimmedCat, "all") {
		escaped := regexp.QuoteMeta(trimmedCat)
		words := regexp.MustCompile(`[\s,&]+`).Split(trimmedCat, -1)
		var validWords []string
		for _, w := range words {
			if len(w) > 2 {
				validWords = append(validWords, regexp.QuoteMeta(w))
			}
		}

		pattern := escaped
		if len(validWords) > 0 {
			pattern = fmt.Sprintf("(%s|%s)", escaped, strings.Join(validWords, "|"))
		}
		filter["product.category"] = bson.M{
			"$regex":   pattern,
			"$options": "i",
		}
	}

	opts := options.Find().SetSort(bson.D{{Key: "_id", Value: -1}}).SetLimit(500)
	cursor, err := s.reviewsColl.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to query reviews: %w", err)
	}
	defer cursor.Close(ctx)

	var reviews []models.Review
	if err := cursor.All(ctx, &reviews); err != nil {
		return nil, fmt.Errorf("failed to decode reviews: %w", err)
	}

	if reviews == nil {
		reviews = []models.Review{}
	}

	s.populateAuthorPicsAndComments(ctx, reviews)
	return reviews, nil
}

// GetMyReviews returns only the reviews authored by the authenticated user.
func (s *ReviewService) GetMyReviews(ctx context.Context, userID, username string) ([]models.Review, error) {
	var orClauses []bson.M
	if oid, err := bson.ObjectIDFromHex(userID); err == nil {
		orClauses = append(orClauses, bson.M{"user.id": oid})
	}
	if userID != "" {
		orClauses = append(orClauses, bson.M{"user.id": userID})
	}
	if username != "" {
		orClauses = append(orClauses, bson.M{"user.name": username})
	}

	filter := bson.M{}
	if len(orClauses) > 0 {
		filter["$or"] = orClauses
	}

	opts := options.Find().SetSort(bson.D{{Key: "_id", Value: -1}}).SetLimit(500)
	cursor, err := s.reviewsColl.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to query user reviews: %w", err)
	}
	defer cursor.Close(ctx)

	var reviews []models.Review
	if err := cursor.All(ctx, &reviews); err != nil {
		return nil, fmt.Errorf("failed to decode user reviews: %w", err)
	}

	if reviews == nil {
		reviews = []models.Review{}
	}

	s.populateAuthorPicsAndComments(ctx, reviews)
	return reviews, nil
}

// GetReviewByID fetches a single review by its hex ObjectID with resolved profilePic and comment count.
func (s *ReviewService) GetReviewByID(ctx context.Context, id string) (*models.Review, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var rev models.Review
	err = s.reviewsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&rev)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	// Resolve author profilePic, role (for real Reviewpedia users), and count comments concurrently
	var wg sync.WaitGroup
	var profilePic string
	var authorRole string
	var count int64

	wg.Add(2)
	go func() {
		defer wg.Done()
		if rev.Source.IsScraped {
			return
		}
		projOpts := options.FindOne().SetProjection(bson.M{"profilePic": 1, "role": 1})
		if rev.User.ID != "" {
			if userOID, err := bson.ObjectIDFromHex(rev.User.ID); err == nil {
				var u models.User
				if err := s.usersColl.FindOne(ctx, bson.M{"_id": userOID}, projOpts).Decode(&u); err == nil {
					profilePic = u.ProfilePic
					authorRole = u.Role
					return
				}
			}
		}
		if rev.User.Name != "" {
			var u models.User
			if err := s.usersColl.FindOne(ctx, bson.M{"username": rev.User.Name}, projOpts).Decode(&u); err == nil {
				profilePic = u.ProfilePic
				authorRole = u.Role
			}
		}
	}()

	go func() {
		defer wg.Done()
		count, _ = s.commentsColl.CountDocuments(ctx, bson.M{"reviewId": rev.ID})
	}()

	wg.Wait()
	if !rev.Source.IsScraped {
		if profilePic != "" {
			rev.User.ProfilePic = profilePic
		}
		if authorRole != "" {
			rev.User.Role = authorRole
		}
	} else {
		rev.User.Role = ""
	}
	rev.CommentsCount = int(count)
	if rev.Likes == nil {
		rev.Likes = []string{}
	}

	return &rev, nil
}

// CreateReview enforces the 128 MB quota, uploads media, assigns H3 coordinates, and saves the review.
func (s *ReviewService) CreateReview(ctx context.Context, input CreateReviewInput, files []UploadedFile, userID, username string) (*models.Review, error) {
	var totalNewSize int64
	for _, f := range files {
		totalNewSize += f.Size
	}

	// Fetch user document for quota and profilePic
	var userDoc models.User
	var foundUser bool
	if userID != "" {
		if uOID, err := bson.ObjectIDFromHex(userID); err == nil {
			if err := s.usersColl.FindOne(ctx, bson.M{"_id": uOID}).Decode(&userDoc); err == nil {
				foundUser = true
			}
		}
	}
	if !foundUser && username != "" {
		if err := s.usersColl.FindOne(ctx, bson.M{"username": username}).Decode(&userDoc); err == nil {
			foundUser = true
		}
	}

	// Quota validation
	if foundUser && totalNewSize > 0 {
		if err := CheckQuota(userDoc.TotalMediaBytes, totalNewSize); err != nil {
			return nil, err
		}
	}

	// Upload files to Cloudinary
	mediaArray := make([]models.MediaItem, 0, len(files))
	for _, f := range files {
		item, err := s.mediaSvc.Upload(ctx, f.Filename, f.Data, f.ContentType)
		if err != nil {
			if len(mediaArray) > 0 {
				go s.mediaSvc.DeleteMediaParallel(context.Background(), mediaArray)
			}
			return nil, fmt.Errorf("failed to upload %s: %w", f.Filename, err)
		}
		mediaArray = append(mediaArray, item)
	}

	// Calculate H3 index
	lat := input.Location.Lat
	lng := input.Location.Lng
	if lat == 0 && lng == 0 {
		lat = 28.7041
		lng = 77.1025
	}
	h3Index := utils.LatLngToCell(lat, lng, 9)

	authorID := userID
	authorName := username
	if authorName == "" {
		authorName = input.User.Name
	}
	if authorName == "" {
		authorName = fmt.Sprintf("LocalUser%d", rand.Intn(900)+100)
	}

	authorPic := ""
	authorRole := models.RoleUser
	if foundUser {
		authorPic = userDoc.ProfilePic
		if userDoc.Role != "" {
			authorRole = userDoc.Role
		}
	}

	trustScore := input.Analytics.TrustScore
	if trustScore == 0 {
		trustScore = float64(rand.Intn(40) + 60)
	}
	sentimentScore := input.ReviewContent.Rating / 5.0
	if sentimentScore == 0 {
		sentimentScore = 0.5
	}

	reviewTitle := input.ReviewContent.Title
	if reviewTitle == "" && input.ReviewContent.Text != "" {
		if len(input.ReviewContent.Text) > 50 {
			reviewTitle = input.ReviewContent.Text[:50]
		} else {
			reviewTitle = input.ReviewContent.Text
		}
	}

	platform := input.Source.Platform
	if platform == "" {
		platform = "Reviewpedia"
	}

	city := input.Location.City
	if city == "" {
		city = "Local"
	}

	now := time.Now().UTC()
	rev := models.Review{
		ID: bson.NewObjectID(),
		Product: models.ProductInfo{
			Name:         input.Product.Name,
			Brand:        input.Product.Brand,
			Category:     input.Product.Category,
			PurchaseLink: input.Product.PurchaseLink,
			PurchaseType: input.Product.PurchaseType,
			PurchaseMeta: input.Product.PurchaseMeta,
		},
		ReviewContent: models.ReviewContent{
			Title:  reviewTitle,
			Text:   input.ReviewContent.Text,
			Rating: input.ReviewContent.Rating,
			Media:  mediaArray,
		},
		User: models.ReviewUser{
			ID:         authorID,
			Name:       authorName,
			ProfilePic: authorPic,
			Role:       authorRole,
		},
		Source: models.ReviewSource{
			Platform:  platform,
			IsScraped: false,
		},
		Location: models.ReviewLocation{
			City:    city,
			Lat:     lat,
			Lng:     lng,
			H3Index: h3Index,
		},
		Metadata: models.ReviewMetadata{
			Date: now.Format("2006-01-02"),
		},
		Analytics: models.ReviewAnalytics{
			SentimentScore: sentimentScore,
			TrustScore:     trustScore,
			DemandSignals:  input.Analytics.DemandSignals,
		},
		Likes:         []string{},
		CommentsCount: 0,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	_, err := s.reviewsColl.InsertOne(ctx, rev)
	if err != nil {
		if len(mediaArray) > 0 {
			go s.mediaSvc.DeleteMediaParallel(context.Background(), mediaArray)
		}
		return nil, fmt.Errorf("failed to insert review: %w", err)
	}

	// Increment user's totalMediaBytes only after review persistence succeeds
	if foundUser && totalNewSize > 0 {
		_, _ = s.usersColl.UpdateOne(ctx, bson.M{"_id": userDoc.ID}, bson.M{"$inc": bson.M{"totalMediaBytes": totalNewSize}})
	}

	return &rev, nil
}

// UpdateReview updates review fields, removes discarded media from Cloudinary, and handles re-ordering.
func (s *ReviewService) UpdateReview(ctx context.Context, id string, input UpdateReviewInput, files []UploadedFile, userID, username string, isAdmin bool) (*models.Review, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var rev models.Review
	if err := s.reviewsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&rev); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	// Authorize update
	isOwner := (rev.User.ID != "" && rev.User.ID == userID) ||
		(rev.User.Name != "" && rev.User.Name == username) ||
		isAdmin
	if !isOwner {
		return nil, ErrUnauthorized
	}

	var totalNewSize int64
	for _, f := range files {
		totalNewSize += f.Size
	}

	// Detect removed old media
	keptURLs := make(map[string]bool)
	for _, m := range input.ExistingMedia {
		keptURLs[m.URL] = true
	}

	var removedMedia []models.MediaItem
	var removedOldSize int64
	for _, oldM := range rev.ReviewContent.Media {
		if !keptURLs[oldM.URL] {
			removedMedia = append(removedMedia, oldM)
			removedOldSize += oldM.Size
		}
	}

	diff := totalNewSize - removedOldSize

	// Check review owner's quota on positive diff (prioritize review author over acting moderator)
	var userDoc models.User
	var foundUser bool
	if rev.User.ID != "" {
		if uOID, err := bson.ObjectIDFromHex(rev.User.ID); err == nil {
			if err := s.usersColl.FindOne(ctx, bson.M{"_id": uOID}).Decode(&userDoc); err == nil {
				foundUser = true
			}
		}
	}
	if !foundUser && rev.User.Name != "" && !rev.Source.IsScraped {
		if err := s.usersColl.FindOne(ctx, bson.M{"username": rev.User.Name}).Decode(&userDoc); err == nil {
			foundUser = true
		}
	}
	if !foundUser && userID != "" {
		if uOID, err := bson.ObjectIDFromHex(userID); err == nil {
			if err := s.usersColl.FindOne(ctx, bson.M{"_id": uOID}).Decode(&userDoc); err == nil {
				foundUser = true
			}
		}
	}
	if !foundUser && username != "" {
		if err := s.usersColl.FindOne(ctx, bson.M{"username": username}).Decode(&userDoc); err == nil {
			foundUser = true
		}
	}

	if foundUser && diff > 0 {
		if err := CheckQuota(userDoc.TotalMediaBytes, diff); err != nil {
			return nil, err
		}
	}

	// Upload new files
	var newUploadedMedia []models.MediaItem
	for _, f := range files {
		item, err := s.mediaSvc.Upload(ctx, f.Filename, f.Data, f.ContentType)
		if err != nil {
			if len(newUploadedMedia) > 0 {
				go s.mediaSvc.DeleteMediaParallel(context.Background(), newUploadedMedia)
			}
			return nil, fmt.Errorf("failed to upload new file %s: %w", f.Filename, err)
		}
		newUploadedMedia = append(newUploadedMedia, item)
	}

	// Construct updated media list respecting order
	var updatedMedia []models.MediaItem
	if len(input.MediaOrder) > 0 {
		var newIdx int
		for _, orderItem := range input.MediaOrder {
			if orderItem.Type == "existing" {
				for _, ex := range input.ExistingMedia {
					if ex.URL == orderItem.URL {
						updatedMedia = append(updatedMedia, ex)
						break
					}
				}
			} else if orderItem.Type == "new" {
				if newIdx < len(newUploadedMedia) {
					updatedMedia = append(updatedMedia, newUploadedMedia[newIdx])
					newIdx++
				}
			}
		}
	} else {
		updatedMedia = append(updatedMedia, input.ExistingMedia...)
		updatedMedia = append(updatedMedia, newUploadedMedia...)
	}

	// Update fields
	if input.Product != nil {
		if input.Product.Name != "" {
			rev.Product.Name = input.Product.Name
		}
		if input.Product.Brand != "" {
			rev.Product.Brand = input.Product.Brand
		}
		if input.Product.Category != "" {
			rev.Product.Category = input.Product.Category
		}
		rev.Product.PurchaseLink = input.Product.PurchaseLink
		if input.Product.PurchaseType != "" {
			rev.Product.PurchaseType = input.Product.PurchaseType
		}
		if input.Product.PurchaseMeta.URL != "" || input.Product.PurchaseMeta.Title != "" {
			rev.Product.PurchaseMeta = input.Product.PurchaseMeta
		}
	}

	if input.ReviewContent != nil {
		if input.ReviewContent.Text != "" {
			rev.ReviewContent.Text = input.ReviewContent.Text
			if len(input.ReviewContent.Text) > 50 {
				rev.ReviewContent.Title = input.ReviewContent.Text[:50]
			} else {
				rev.ReviewContent.Title = input.ReviewContent.Text
			}
		}
		if input.ReviewContent.Rating > 0 {
			rev.ReviewContent.Rating = input.ReviewContent.Rating
			rev.Analytics.SentimentScore = input.ReviewContent.Rating / 5.0
		}
	}
	rev.ReviewContent.Media = updatedMedia
	rev.UpdatedAt = time.Now().UTC()

	_, err = s.reviewsColl.ReplaceOne(ctx, bson.M{"_id": oid}, rev)
	if err != nil {
		if len(newUploadedMedia) > 0 {
			go s.mediaSvc.DeleteMediaParallel(context.Background(), newUploadedMedia)
		}
		return nil, fmt.Errorf("failed to update review: %w", err)
	}

	if foundUser && diff != 0 {
		newTotal := int64(math.Max(0, float64(userDoc.TotalMediaBytes+diff)))
		_, _ = s.usersColl.UpdateOne(ctx, bson.M{"_id": userDoc.ID}, bson.M{"$set": bson.M{"totalMediaBytes": newTotal}})
	}

	// Delete removed media concurrently via goroutines only after database replacement succeeds
	if len(removedMedia) > 0 {
		go s.mediaSvc.DeleteMediaParallel(context.Background(), removedMedia)
	}

	return &rev, nil
}

// DeleteReview deletes the review document, cleans up Cloudinary assets, and decrements user storage.
func (s *ReviewService) DeleteReview(ctx context.Context, id string, userID, username string, isAdmin bool) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}

	var rev models.Review
	if err := s.reviewsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&rev); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrNotFound
		}
		return err
	}

	isOwner := (rev.User.ID != "" && rev.User.ID == userID) ||
		(rev.User.Name != "" && rev.User.Name == username) ||
		isAdmin
	if !isOwner {
		return ErrUnauthorized
	}

	var bytesToSubtract int64
	for _, m := range rev.ReviewContent.Media {
		bytesToSubtract += m.Size
	}

	// Concurrently delete assets from Cloudinary
	if len(rev.ReviewContent.Media) > 0 {
		go s.mediaSvc.DeleteMediaParallel(context.Background(), rev.ReviewContent.Media)
	}

	// Decrement review owner's storage (not moderator's)
	if bytesToSubtract > 0 {
		var userFilter bson.M
		if rev.User.ID != "" {
			if uOID, err := bson.ObjectIDFromHex(rev.User.ID); err == nil {
				userFilter = bson.M{"_id": uOID}
			}
		}
		if userFilter == nil && rev.User.Name != "" && !rev.Source.IsScraped {
			userFilter = bson.M{"username": rev.User.Name}
		}
		if userFilter == nil && userID != "" {
			if uOID, err := bson.ObjectIDFromHex(userID); err == nil {
				userFilter = bson.M{"_id": uOID}
			}
		}
		if userFilter == nil && username != "" {
			userFilter = bson.M{"username": username}
		}

		if userFilter != nil {
			var u models.User
			if err := s.usersColl.FindOne(ctx, userFilter).Decode(&u); err == nil {
				newTotal := int64(math.Max(0, float64(u.TotalMediaBytes-bytesToSubtract)))
				_, _ = s.usersColl.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"totalMediaBytes": newTotal}})
			}
		}
	}

	_, err = s.reviewsColl.DeleteOne(ctx, bson.M{"_id": oid})
	return err
}

// ToggleLikeReview toggles user ID in review.likes via atomic $pull / $addToSet.
func (s *ReviewService) ToggleLikeReview(ctx context.Context, id string, userID string) (*LikeResult, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrUnauthorized
	}

	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var rev models.Review
	if err := s.reviewsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&rev); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	hasLiked := false
	for _, l := range rev.Likes {
		if l == userID {
			hasLiked = true
			break
		}
	}

	var updateDoc bson.M
	if hasLiked {
		updateDoc = bson.M{"$pull": bson.M{"likes": userID}}
	} else {
		updateDoc = bson.M{"$addToSet": bson.M{"likes": userID}}
	}

	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated models.Review
	err = s.reviewsColl.FindOneAndUpdate(ctx, bson.M{"_id": oid}, updateDoc, opts).Decode(&updated)
	if err != nil {
		return nil, err
	}

	likes := updated.Likes
	if likes == nil {
		likes = []string{}
	}

	return &LikeResult{
		Success:    true,
		Likes:      likes,
		LikesCount: len(likes),
		IsLiked:    !hasLiked,
	}, nil
}

// UpdatePurchaseInfo modifies purchaseLink, purchaseType, and purchaseMeta for a review.
func (s *ReviewService) UpdatePurchaseInfo(ctx context.Context, id string, input PurchaseInfoInput, userID, username string, isAdmin bool) (*models.Review, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var rev models.Review
	if err := s.reviewsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&rev); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	isOwner := (rev.User.ID != "" && rev.User.ID == userID) ||
		(rev.User.Name != "" && rev.User.Name == username) ||
		isAdmin
	if !isOwner {
		return nil, ErrUnauthorized
	}

	if input.PurchaseLink != nil {
		rev.Product.PurchaseLink = *input.PurchaseLink
	}
	if input.PurchaseType != "" {
		rev.Product.PurchaseType = input.PurchaseType
	} else if rev.Product.PurchaseType == "" {
		rev.Product.PurchaseType = "online"
	}
	if input.PurchaseMeta != nil {
		rev.Product.PurchaseMeta = *input.PurchaseMeta
	}
	rev.UpdatedAt = time.Now().UTC()

	_, err = s.reviewsColl.ReplaceOne(ctx, bson.M{"_id": oid}, rev)
	if err != nil {
		return nil, err
	}

	return &rev, nil
}

// GetComments fetches all comments and replies for a review, resolving author profile pics.
func (s *ReviewService) GetComments(ctx context.Context, reviewID string) ([]models.Comment, error) {
	revOID, err := bson.ObjectIDFromHex(reviewID)
	if err != nil {
		return nil, ErrNotFound
	}

	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}})
	cursor, err := s.commentsColl.Find(ctx, bson.M{"reviewId": revOID}, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var comments []models.Comment
	if err := cursor.All(ctx, &comments); err != nil {
		return nil, err
	}

	if comments == nil {
		comments = []models.Comment{}
	}

	// Resolve author profile pics
	var userIDs []bson.ObjectID
	var usernames []string
	for _, c := range comments {
		if c.User.ID != "" {
			if uOID, err := bson.ObjectIDFromHex(c.User.ID); err == nil {
				userIDs = append(userIDs, uOID)
			}
		}
		if c.User.Name != "" {
			usernames = append(usernames, c.User.Name)
		}
	}

	userMap := make(map[string]models.User)
	if len(userIDs) > 0 || len(usernames) > 0 {
		var userFilter bson.M
		if len(userIDs) > 0 && len(usernames) > 0 {
			userFilter = bson.M{"$or": []bson.M{
				{"_id": bson.M{"$in": userIDs}},
				{"username": bson.M{"$in": usernames}},
			}}
		} else if len(userIDs) > 0 {
			userFilter = bson.M{"_id": bson.M{"$in": userIDs}}
		} else {
			userFilter = bson.M{"username": bson.M{"$in": usernames}}
		}

		projOpts := options.Find().SetProjection(bson.M{"username": 1, "profilePic": 1, "role": 1})
		userCursor, err := s.usersColl.Find(ctx, userFilter, projOpts)
		if err == nil {
			defer userCursor.Close(ctx)
			var users []models.User
			if err := userCursor.All(ctx, &users); err == nil {
				for _, u := range users {
					userMap[u.ID.Hex()] = u
					userMap[u.Username] = u
				}
			}
		}
	}

	for i := range comments {
		if u, ok := userMap[comments[i].User.ID]; ok {
			if u.ProfilePic != "" {
				comments[i].User.ProfilePic = u.ProfilePic
			}
			if u.Role != "" {
				comments[i].User.Role = u.Role
			}
		} else if u, ok := userMap[comments[i].User.Name]; ok {
			if u.ProfilePic != "" {
				comments[i].User.ProfilePic = u.ProfilePic
			}
			if u.Role != "" {
				comments[i].User.Role = u.Role
			}
		}
		if comments[i].User.Role == "" {
			comments[i].User.Role = models.RoleUser
		}
		if comments[i].Likes == nil {
			comments[i].Likes = []string{}
		}
	}

	return comments, nil
}

// AddComment saves a new comment or threaded reply onto a review.
func (s *ReviewService) AddComment(ctx context.Context, reviewID string, input AddCommentInput, userID, username, profilePic string) (*models.Comment, error) {
	text := strings.TrimSpace(input.Text)
	if text == "" {
		return nil, fmt.Errorf("%w: comment text is required", ErrBadRequest)
	}

	revOID, err := bson.ObjectIDFromHex(reviewID)
	if err != nil {
		return nil, ErrNotFound
	}

	var rev models.Review
	if err := s.reviewsColl.FindOne(ctx, bson.M{"_id": revOID}).Decode(&rev); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var parentOID *bson.ObjectID
	if strings.TrimSpace(input.ParentID) != "" {
		pOID, err := bson.ObjectIDFromHex(input.ParentID)
		if err != nil {
			return nil, fmt.Errorf("%w: parent comment not found", ErrNotFound)
		}
		var parentComment models.Comment
		if err := s.commentsColl.FindOne(ctx, bson.M{"_id": pOID}).Decode(&parentComment); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return nil, fmt.Errorf("%w: parent comment not found", ErrNotFound)
			}
			return nil, err
		}
		parentOID = &pOID
	}

	authorRole := models.RoleUser
	if uOID, err := bson.ObjectIDFromHex(userID); err == nil {
		var u models.User
		if err := s.usersColl.FindOne(ctx, bson.M{"_id": uOID}, options.FindOne().SetProjection(bson.M{"role": 1})).Decode(&u); err == nil && u.Role != "" {
			authorRole = u.Role
		}
	}

	now := time.Now().UTC()
	comment := models.Comment{
		ID:       bson.NewObjectID(),
		ReviewID: revOID,
		ParentID: parentOID,
		User: models.CommentUser{
			ID:         userID,
			Name:       username,
			ProfilePic: profilePic,
			Role:       authorRole,
		},
		Text:      text,
		Likes:     []string{},
		CreatedAt: now,
		UpdatedAt: now,
	}

	_, err = s.commentsColl.InsertOne(ctx, comment)
	if err != nil {
		return nil, fmt.Errorf("failed to save comment: %w", err)
	}

	return &comment, nil
}

// ToggleLikeComment toggles user liking on a comment atomically.
func (s *ReviewService) ToggleLikeComment(ctx context.Context, commentID string, userID string) (*LikeResult, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrUnauthorized
	}

	cOID, err := bson.ObjectIDFromHex(commentID)
	if err != nil {
		return nil, ErrNotFound
	}

	var comment models.Comment
	if err := s.commentsColl.FindOne(ctx, bson.M{"_id": cOID}).Decode(&comment); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	hasLiked := false
	for _, l := range comment.Likes {
		if l == userID {
			hasLiked = true
			break
		}
	}

	var updateDoc bson.M
	if hasLiked {
		updateDoc = bson.M{"$pull": bson.M{"likes": userID}}
	} else {
		updateDoc = bson.M{"$addToSet": bson.M{"likes": userID}}
	}

	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated models.Comment
	err = s.commentsColl.FindOneAndUpdate(ctx, bson.M{"_id": cOID}, updateDoc, opts).Decode(&updated)
	if err != nil {
		return nil, err
	}

	likes := updated.Likes
	if likes == nil {
		likes = []string{}
	}

	return &LikeResult{
		Success:    true,
		Likes:      likes,
		LikesCount: len(likes),
		IsLiked:    !hasLiked,
	}, nil
}

// DeleteComment recursively collects all descendant comment IDs and deletes them in a single atomic query.
func (s *ReviewService) DeleteComment(ctx context.Context, reviewID, commentID string, userID, username string, isAdmin bool) error {
	cOID, err := bson.ObjectIDFromHex(commentID)
	if err != nil {
		return ErrNotFound
	}

	var comment models.Comment
	if err := s.commentsColl.FindOne(ctx, bson.M{"_id": cOID}).Decode(&comment); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrNotFound
		}
		return err
	}

	isAuthor := (comment.User.ID != "" && comment.User.ID == userID) ||
		(comment.User.Name != "" && comment.User.Name == username) ||
		isAdmin
	if !isAuthor {
		return ErrUnauthorized
	}

	// BFS traversal to collect all nested descendant IDs with cycle guard
	visited := make(map[bson.ObjectID]bool)
	visited[cOID] = true
	queue := []bson.ObjectID{cOID}
	var allDescendants []bson.ObjectID

	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]

		cursor, err := s.commentsColl.Find(ctx, bson.M{"parentId": parentID})
		if err != nil {
			continue
		}

		var children []models.Comment
		if err := cursor.All(ctx, &children); err == nil {
			for _, child := range children {
				if !visited[child.ID] {
					visited[child.ID] = true
					allDescendants = append(allDescendants, child.ID)
					queue = append(queue, child.ID)
				}
			}
		}
		cursor.Close(ctx)
	}

	// Single atomic bulk deletion of all descendants
	if len(allDescendants) > 0 {
		_, _ = s.commentsColl.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": allDescendants}})
	}

	// Delete target comment
	_, err = s.commentsColl.DeleteOne(ctx, bson.M{"_id": cOID})
	return err
}

// Helper: populate author pics, roles (only for real Reviewpedia reviews), and comment counts
func (s *ReviewService) populateAuthorPicsAndComments(ctx context.Context, reviews []models.Review) {
	if len(reviews) == 0 {
		return
	}

	var reviewOIDs []bson.ObjectID
	var userOIDs []bson.ObjectID
	var usernames []string

	for _, r := range reviews {
		reviewOIDs = append(reviewOIDs, r.ID)
		if r.Source.IsScraped {
			continue
		}
		if r.User.ID != "" {
			if uOID, err := bson.ObjectIDFromHex(r.User.ID); err == nil {
				userOIDs = append(userOIDs, uOID)
			}
		}
		if r.User.Name != "" {
			usernames = append(usernames, r.User.Name)
		}
	}

	userMap := make(map[string]models.User)
	countMap := make(map[string]int)

	var wg sync.WaitGroup
	if len(userOIDs) > 0 || len(usernames) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var userFilter bson.M
			if len(userOIDs) > 0 && len(usernames) > 0 {
				userFilter = bson.M{"$or": []bson.M{
					{"_id": bson.M{"$in": userOIDs}},
					{"username": bson.M{"$in": usernames}},
				}}
			} else if len(userOIDs) > 0 {
				userFilter = bson.M{"_id": bson.M{"$in": userOIDs}}
			} else {
				userFilter = bson.M{"username": bson.M{"$in": usernames}}
			}

			findOpts := options.Find().SetProjection(bson.M{"username": 1, "profilePic": 1, "role": 1})
			cursor, err := s.usersColl.Find(ctx, userFilter, findOpts)
			if err == nil {
				defer cursor.Close(ctx)
				var users []models.User
				if err := cursor.All(ctx, &users); err == nil {
					for _, u := range users {
						userMap[u.ID.Hex()] = u
						userMap[u.Username] = u
					}
				}
			}
		}()
	}

	// Aggregate comment counts concurrently
	wg.Add(1)
	go func() {
		defer wg.Done()
		pipeline := mongo.Pipeline{
			bson.D{{Key: "$match", Value: bson.D{{Key: "reviewId", Value: bson.D{{Key: "$in", Value: reviewOIDs}}}}}},
			bson.D{{Key: "$group", Value: bson.D{
				{Key: "_id", Value: "$reviewId"},
				{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
			}}},
		}

		cursor, err := s.commentsColl.Aggregate(ctx, pipeline)
		if err == nil {
			defer cursor.Close(ctx)
			type countResult struct {
				ReviewID bson.ObjectID `bson:"_id"`
				Count    int           `bson:"count"`
			}
			var results []countResult
			if err := cursor.All(ctx, &results); err == nil {
				for _, res := range results {
					countMap[res.ReviewID.Hex()] = res.Count
				}
			}
		}
	}()

	wg.Wait()

	for i := range reviews {
		idHex := reviews[i].ID.Hex()
		reviews[i].CommentsCount = countMap[idHex]
		if reviews[i].Likes == nil {
			reviews[i].Likes = []string{}
		}
		if reviews[i].Source.IsScraped {
			reviews[i].User.Role = ""
			continue
		}
		if u, ok := userMap[reviews[i].User.ID]; ok {
			if u.ProfilePic != "" {
				reviews[i].User.ProfilePic = u.ProfilePic
			}
			if u.Role != "" {
				reviews[i].User.Role = u.Role
			}
		} else if u, ok := userMap[reviews[i].User.Name]; ok {
			if u.ProfilePic != "" {
				reviews[i].User.ProfilePic = u.ProfilePic
			}
			if u.Role != "" {
				reviews[i].User.Role = u.Role
			}
		}
	}
}
