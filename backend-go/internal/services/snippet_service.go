package services

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"reviewpedia-backend/internal/models"
)

// CreateSnippetInput encapsulates payloads for snippet creation.
type CreateSnippetInput struct {
	Product  models.SnippetProduct `json:"product"`
	Caption  string                `json:"caption"`
	Duration float64               `json:"duration"`
}

// SnippetService handles CRUD operations, likes, views, embedded comments, and storage quota cleanup for video snippets.
type SnippetService struct {
	db           *mongo.Database
	snippetsColl *mongo.Collection
	usersColl    *mongo.Collection
	mediaSvc     *MediaService
}

// NewSnippetService constructs a new SnippetService.
func NewSnippetService(db *mongo.Database, mediaSvc *MediaService) *SnippetService {
	return &SnippetService{
		db:           db,
		snippetsColl: db.Collection("snippets"),
		usersColl:    db.Collection("users"),
		mediaSvc:     mediaSvc,
	}
}

// SnippetsCollection returns the underlying MongoDB collection for snippets.
func (s *SnippetService) SnippetsCollection() *mongo.Collection {
	return s.snippetsColl
}

// UsersCollection returns the underlying MongoDB collection for users.
func (s *SnippetService) UsersCollection() *mongo.Collection {
	return s.usersColl
}

// GetSnippets returns snippets matching category and/or search filters with pagination.
// Guaranteed to return a non-nil flat array `[]models.Snippet{}`.
func (s *SnippetService) GetSnippets(ctx context.Context, category, search string, skip, limit int, currentUserID string) ([]models.Snippet, error) {
	filter := bson.M{}

	if trimmedCat := strings.TrimSpace(category); trimmedCat != "" && !strings.EqualFold(trimmedCat, "all") {
		escaped := regexp.QuoteMeta(trimmedCat)
		filter["product.category"] = bson.M{
			"$regex":   fmt.Sprintf("^%s$", escaped),
			"$options": "i",
		}
	}

	if trimmedSearch := strings.TrimSpace(search); trimmedSearch != "" {
		filter["$text"] = bson.M{"$search": trimmedSearch}
	}

	if limit <= 0 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if skip < 0 {
		skip = 0
	}

	findOpts := options.Find().
		SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).
		SetSkip(int64(skip)).
		SetLimit(int64(limit))

	cursor, err := s.snippetsColl.Find(ctx, filter, findOpts)
	if err != nil {
		// Fallback for search in case text index is not available in mock/test
		if filter["$text"] != nil {
			delete(filter, "$text")
			rgx := bson.M{"$regex": regexp.QuoteMeta(strings.TrimSpace(search)), "$options": "i"}
			filter["$or"] = []bson.M{
				{"product.name": rgx},
				{"product.brand": rgx},
				{"caption": rgx},
			}
			cursor, err = s.snippetsColl.Find(ctx, filter, findOpts)
			if err != nil {
				return nil, fmt.Errorf("failed to query snippets: %w", err)
			}
		} else {
			return nil, fmt.Errorf("failed to query snippets: %w", err)
		}
	}
	defer cursor.Close(ctx)

	var snippets []models.Snippet
	if err := cursor.All(ctx, &snippets); err != nil {
		return nil, fmt.Errorf("failed to decode snippets: %w", err)
	}

	if snippets == nil {
		snippets = []models.Snippet{}
	}

	s.populateAuthorProfiles(ctx, snippets)

	for i := range snippets {
		snippets[i].LikesCount = len(snippets[i].Likes)
		snippets[i].CommentsCount = len(snippets[i].Comments)
		snippets[i].IsLiked = false
		if currentUserID != "" {
			for _, liker := range snippets[i].Likes {
				if liker == currentUserID {
					snippets[i].IsLiked = true
					break
				}
			}
		}
	}

	return snippets, nil
}

// GetSnippetByID retrieves a snippet by hex ID, populating latest author info and computed fields.
func (s *SnippetService) GetSnippetByID(ctx context.Context, id string, currentUserID string) (*models.Snippet, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var snippet models.Snippet
	if err := s.snippetsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&snippet); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	snippetsList := []models.Snippet{snippet}
	s.populateAuthorProfiles(ctx, snippetsList)
	snippet = snippetsList[0]

	snippet.LikesCount = len(snippet.Likes)
	snippet.CommentsCount = len(snippet.Comments)
	snippet.IsLiked = false
	if currentUserID != "" {
		for _, liker := range snippet.Likes {
			if liker == currentUserID {
				snippet.IsLiked = true
				break
			}
		}
	}

	return &snippet, nil
}

// CreateSnippet validates inputs, verifies user quota, uploads video, increments user storage, and creates snippet.
func (s *SnippetService) CreateSnippet(ctx context.Context, input CreateSnippetInput, video UploadedFile, userID, username string) (*models.Snippet, error) {
	if len(video.Data) == 0 || video.Size == 0 {
		return nil, fmt.Errorf("%w: A video file is required to create a snippet", ErrBadRequest)
	}

	productName := strings.TrimSpace(input.Product.Name)
	if productName == "" {
		return nil, fmt.Errorf("%w: Product name is required", ErrBadRequest)
	}

	if input.Product.Rating < 1 || input.Product.Rating > 5 {
		return nil, fmt.Errorf("%w: A valid rating between 1 and 5 is required", ErrBadRequest)
	}

	if input.Duration > 62 {
		return nil, fmt.Errorf("%w: Snippet videos must be 60 seconds or under", ErrBadRequest)
	}

	// Lookup user
	var userFilter bson.M
	if uOID, err := bson.ObjectIDFromHex(userID); err == nil {
		userFilter = bson.M{"_id": uOID}
	} else if username != "" {
		userFilter = bson.M{"username": username}
	} else {
		return nil, fmt.Errorf("%w: User not found", ErrNotFound)
	}

	var userDoc models.User
	if err := s.usersColl.FindOne(ctx, userFilter).Decode(&userDoc); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, fmt.Errorf("%w: User not found", ErrNotFound)
		}
		return nil, err
	}

	// Verify storage quota (128 MB)
	if err := CheckQuota(userDoc.TotalMediaBytes, video.Size); err != nil {
		return nil, err
	}

	// Upload video to Cloudinary
	mediaItem, err := s.mediaSvc.Upload(ctx, video.Filename, video.Data, video.ContentType)
	if err != nil {
		return nil, fmt.Errorf("failed to upload video to Cloudinary: %w", err)
	}

	// Increment user's totalMediaBytes atomically
	_, err = s.usersColl.UpdateOne(ctx, bson.M{"_id": userDoc.ID}, bson.M{"$inc": bson.M{"totalMediaBytes": mediaItem.Size}})
	if err != nil {
		// Attempt Cloudinary cleanup if user update failed
		_ = s.mediaSvc.Delete(ctx, ExtractPublicID(mediaItem.URL), "video")
		return nil, fmt.Errorf("failed to update user storage quota: %w", err)
	}

	category := strings.TrimSpace(input.Product.Category)
	if category == "" {
		category = "General"
	}

	now := time.Now()
	newSnippet := models.Snippet{
		ID:           bson.NewObjectID(),
		VideoURL:     mediaItem.URL,
		ThumbnailURL: "",
		Duration:     math.Round(input.Duration),
		VideoSize:    mediaItem.Size,
		Product: models.SnippetProduct{
			Name:         productName,
			Brand:        strings.TrimSpace(input.Product.Brand),
			Category:     category,
			Rating:       input.Product.Rating,
			PurchaseLink: strings.TrimSpace(input.Product.PurchaseLink),
		},
		Caption: strings.TrimSpace(input.Caption),
		User: models.SnippetUser{
			ID:         userDoc.ID.Hex(),
			Name:       userDoc.Username,
			ProfilePic: userDoc.ProfilePic,
			Role:       userDoc.Role,
		},
		Likes:         []string{},
		Views:         0,
		Comments:      []models.SnippetComment{},
		CreatedAt:     now,
		UpdatedAt:     now,
		LikesCount:    0,
		IsLiked:       false,
		CommentsCount: 0,
	}

	if _, err := s.snippetsColl.InsertOne(ctx, newSnippet); err != nil {
		// Roll back quota and Cloudinary asset
		_, _ = s.usersColl.UpdateOne(ctx, bson.M{"_id": userDoc.ID}, bson.M{"$inc": bson.M{"totalMediaBytes": -mediaItem.Size}})
		_ = s.mediaSvc.Delete(ctx, ExtractPublicID(mediaItem.URL), "video")
		return nil, fmt.Errorf("failed to insert snippet: %w", err)
	}

	return &newSnippet, nil
}

// ToggleLikeSnippet toggles user ID in snippet.likes via atomic $pull / $addToSet queries.
func (s *SnippetService) ToggleLikeSnippet(ctx context.Context, id string, userID string) (*LikeResult, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrUnauthorized
	}

	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var snippet models.Snippet
	if err := s.snippetsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&snippet); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	hasLiked := false
	for _, l := range snippet.Likes {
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
	var updated models.Snippet
	err = s.snippetsColl.FindOneAndUpdate(ctx, bson.M{"_id": oid}, updateDoc, opts).Decode(&updated)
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

// IncrementView atomically increments the views count of a snippet by 1.
func (s *SnippetService) IncrementView(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}

	res, err := s.snippetsColl.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$inc": bson.M{"views": 1}})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSnippet deletes the snippet document, cleans up Cloudinary video assets, and decrements user storage quota.
func (s *SnippetService) DeleteSnippet(ctx context.Context, id string, userID, username string, isAdmin bool) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}

	var snippet models.Snippet
	if err := s.snippetsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&snippet); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrNotFound
		}
		return err
	}

	isAuthor := (snippet.User.ID != "" && snippet.User.ID == userID) ||
		(snippet.User.Name != "" && snippet.User.Name == username) ||
		isAdmin
	if !isAuthor {
		return ErrUnauthorized
	}

	// Concurrently delete Cloudinary video asset
	if snippet.VideoURL != "" {
		items := []models.MediaItem{
			{Type: "video", URL: snippet.VideoURL, Size: snippet.VideoSize},
		}
		if snippet.ThumbnailURL != "" {
			items = append(items, models.MediaItem{Type: "image", URL: snippet.ThumbnailURL})
		}
		go s.mediaSvc.DeleteMediaParallel(context.Background(), items)
	}

	// Atomically decrement owner's totalMediaBytes using $inc
	if snippet.VideoSize > 0 {
		var userFilter bson.M
		if uOID, err := bson.ObjectIDFromHex(snippet.User.ID); err == nil {
			userFilter = bson.M{"_id": uOID}
		} else if snippet.User.Name != "" {
			userFilter = bson.M{"username": snippet.User.Name}
		}

		if userFilter != nil {
			_, _ = s.usersColl.UpdateOne(ctx, userFilter, bson.M{"$inc": bson.M{"totalMediaBytes": -snippet.VideoSize}})
		}
	}

	_, err = s.snippetsColl.DeleteOne(ctx, bson.M{"_id": oid})
	return err
}

// GetComments retrieves all embedded comments for a given snippet.
func (s *SnippetService) GetComments(ctx context.Context, snippetID string) ([]models.SnippetComment, error) {
	oid, err := bson.ObjectIDFromHex(snippetID)
	if err != nil {
		return nil, ErrNotFound
	}

	var snippet models.Snippet
	if err := s.snippetsColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&snippet); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	comments := snippet.Comments
	if comments == nil {
		comments = []models.SnippetComment{}
	}

	// Populate live roles and profile pictures for embedded comment authors
	var cUserOIDs []bson.ObjectID
	var cUsernames []string
	for _, c := range comments {
		if c.User.ID != "" {
			if oid, err := bson.ObjectIDFromHex(c.User.ID); err == nil {
				cUserOIDs = append(cUserOIDs, oid)
			}
		}
		if c.User.Name != "" {
			cUsernames = append(cUsernames, c.User.Name)
		}
	}
	if len(cUserOIDs) > 0 || len(cUsernames) > 0 {
		var uFilter bson.M
		if len(cUserOIDs) > 0 && len(cUsernames) > 0 {
			uFilter = bson.M{"$or": []bson.M{{"_id": bson.M{"$in": cUserOIDs}}, {"username": bson.M{"$in": cUsernames}}}}
		} else if len(cUserOIDs) > 0 {
			uFilter = bson.M{"_id": bson.M{"$in": cUserOIDs}}
		} else {
			uFilter = bson.M{"username": bson.M{"$in": cUsernames}}
		}
		cUserMap := make(map[string]models.User)
		if uCur, err := s.usersColl.Find(ctx, uFilter, options.Find().SetProjection(bson.M{"username": 1, "profilePic": 1, "role": 1})); err == nil {
			var users []models.User
			if err := uCur.All(ctx, &users); err == nil {
				for _, u := range users {
					cUserMap[u.ID.Hex()] = u
					cUserMap[u.Username] = u
				}
			}
			uCur.Close(ctx)
		}
		for i := range comments {
			if u, ok := cUserMap[comments[i].User.ID]; ok {
				if u.ProfilePic != "" {
					comments[i].User.ProfilePic = u.ProfilePic
				}
				if u.Username != "" {
					comments[i].User.Name = u.Username
				}
				if u.Role != "" {
					comments[i].User.Role = u.Role
				}
			} else if u, ok := cUserMap[comments[i].User.Name]; ok {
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
		}
	}
	return comments, nil
}

// AddComment appends an embedded comment or reply to the snippet.
func (s *SnippetService) AddComment(ctx context.Context, snippetID string, text, parentID string, userID, username string) (*models.SnippetComment, error) {
	trimmedText := strings.TrimSpace(text)
	if trimmedText == "" {
		return nil, fmt.Errorf("%w: Comment text cannot be empty", ErrBadRequest)
	}

	sOID, err := bson.ObjectIDFromHex(snippetID)
	if err != nil {
		return nil, ErrNotFound
	}

	// Lookup commenter
	var userFilter bson.M
	if uOID, err := bson.ObjectIDFromHex(userID); err == nil {
		userFilter = bson.M{"_id": uOID}
	} else if username != "" {
		userFilter = bson.M{"username": username}
	} else {
		return nil, fmt.Errorf("%w: User not found", ErrNotFound)
	}

	var userDoc models.User
	if err := s.usersColl.FindOne(ctx, userFilter).Decode(&userDoc); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, fmt.Errorf("%w: User not found", ErrNotFound)
		}
		return nil, err
	}

	var pID *string
	if trimmedPID := strings.TrimSpace(parentID); trimmedPID != "" && trimmedPID != "null" {
		pID = &trimmedPID
	}

	newComment := models.SnippetComment{
		ID: bson.NewObjectID(),
		User: models.SnippetUser{
			ID:         userDoc.ID.Hex(),
			Name:       userDoc.Username,
			ProfilePic: userDoc.ProfilePic,
			Role:       userDoc.Role,
		},
		Text:      trimmedText,
		ParentID:  pID,
		Likes:     []string{},
		CreatedAt: time.Now(),
	}

	res, err := s.snippetsColl.UpdateOne(ctx, bson.M{"_id": sOID}, bson.M{"$push": bson.M{"comments": newComment}})
	if err != nil {
		return nil, err
	}
	if res.MatchedCount == 0 {
		return nil, ErrNotFound
	}

	return &newComment, nil
}

// ToggleLikeComment atomically toggles user ID in an embedded comment's likes array.
func (s *SnippetService) ToggleLikeComment(ctx context.Context, snippetID, commentID, userID string) (*LikeResult, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrUnauthorized
	}

	sOID, err := bson.ObjectIDFromHex(snippetID)
	if err != nil {
		return nil, ErrNotFound
	}

	cOID, err := bson.ObjectIDFromHex(commentID)
	if err != nil {
		return nil, ErrNotFound
	}

	var snippet models.Snippet
	if err := s.snippetsColl.FindOne(ctx, bson.M{"_id": sOID}).Decode(&snippet); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var targetComment *models.SnippetComment
	for i := range snippet.Comments {
		if snippet.Comments[i].ID == cOID {
			targetComment = &snippet.Comments[i]
			break
		}
	}
	if targetComment == nil {
		return nil, fmt.Errorf("%w: Comment not found", ErrNotFound)
	}

	hasLiked := false
	for _, l := range targetComment.Likes {
		if l == userID {
			hasLiked = true
			break
		}
	}

	var updateDoc bson.M
	if hasLiked {
		updateDoc = bson.M{"$pull": bson.M{"comments.$.likes": userID}}
	} else {
		updateDoc = bson.M{"$addToSet": bson.M{"comments.$.likes": userID}}
	}

	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated models.Snippet
	err = s.snippetsColl.FindOneAndUpdate(ctx, bson.M{"_id": sOID, "comments._id": cOID}, updateDoc, opts).Decode(&updated)
	if err != nil {
		return nil, err
	}

	var updatedLikes []string
	for _, c := range updated.Comments {
		if c.ID == cOID {
			updatedLikes = c.Likes
			break
		}
	}
	if updatedLikes == nil {
		updatedLikes = []string{}
	}

	return &LikeResult{
		Success:    true,
		Likes:      updatedLikes,
		LikesCount: len(updatedLikes),
		IsLiked:    !hasLiked,
	}, nil
}

// DeleteComment removes an embedded comment and all its nested replies from the snippet.
func (s *SnippetService) DeleteComment(ctx context.Context, snippetID, commentID, userID, username string, isAdmin bool) ([]models.SnippetComment, error) {
	sOID, err := bson.ObjectIDFromHex(snippetID)
	if err != nil {
		return nil, ErrNotFound
	}

	cOID, err := bson.ObjectIDFromHex(commentID)
	if err != nil {
		return nil, ErrNotFound
	}

	var snippet models.Snippet
	if err := s.snippetsColl.FindOne(ctx, bson.M{"_id": sOID}).Decode(&snippet); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var targetComment *models.SnippetComment
	for i := range snippet.Comments {
		if snippet.Comments[i].ID == cOID {
			targetComment = &snippet.Comments[i]
			break
		}
	}
	if targetComment == nil {
		return nil, fmt.Errorf("%w: Comment not found", ErrNotFound)
	}

	isCommentAuthor := (targetComment.User.ID != "" && targetComment.User.ID == userID) ||
		(targetComment.User.Name != "" && targetComment.User.Name == username)
	isSnippetAuthor := (snippet.User.ID != "" && snippet.User.ID == userID) ||
		(snippet.User.Name != "" && snippet.User.Name == username)

	if !isCommentAuthor && !isSnippetAuthor && !isAdmin {
		return nil, ErrUnauthorized
	}

	// Cascading deletion: collect all descendant comment IDs
	toDelete := map[string]bool{commentID: true, cOID.Hex(): true}
	changed := true
	for changed {
		changed = false
		for _, c := range snippet.Comments {
			cHex := c.ID.Hex()
			if c.ParentID != nil && toDelete[*c.ParentID] && !toDelete[cHex] {
				toDelete[cHex] = true
				changed = true
			}
		}
	}

	var remaining []models.SnippetComment
	for _, c := range snippet.Comments {
		if !toDelete[c.ID.Hex()] {
			remaining = append(remaining, c)
		}
	}
	if remaining == nil {
		remaining = []models.SnippetComment{}
	}

	_, err = s.snippetsColl.UpdateOne(ctx, bson.M{"_id": sOID}, bson.M{"$set": bson.M{"comments": remaining}})
	if err != nil {
		return nil, err
	}

	return remaining, nil
}

// Helper: populate author profile pictures and usernames dynamically from users collection
func (s *SnippetService) populateAuthorProfiles(ctx context.Context, snippets []models.Snippet) {
	if len(snippets) == 0 {
		return
	}

	var userOIDs []bson.ObjectID
	var usernames []string

	for _, snip := range snippets {
		if snip.User.ID != "" {
			if uOID, err := bson.ObjectIDFromHex(snip.User.ID); err == nil {
				userOIDs = append(userOIDs, uOID)
			}
		}
		if snip.User.Name != "" {
			usernames = append(usernames, snip.User.Name)
		}
	}

	userMap := make(map[string]models.User)
	if len(userOIDs) > 0 || len(usernames) > 0 {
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

		cursor, err := s.usersColl.Find(ctx, userFilter)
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
	}

	for i := range snippets {
		if snippets[i].Likes == nil {
			snippets[i].Likes = []string{}
		}
		if snippets[i].Comments == nil {
			snippets[i].Comments = []models.SnippetComment{}
		}

		if u, ok := userMap[snippets[i].User.ID]; ok {
			if u.ProfilePic != "" {
				snippets[i].User.ProfilePic = u.ProfilePic
			}
			if u.Username != "" {
				snippets[i].User.Name = u.Username
			}
			if u.Role != "" {
				snippets[i].User.Role = u.Role
			}
		} else if u, ok := userMap[snippets[i].User.Name]; ok {
			if u.ProfilePic != "" {
				snippets[i].User.ProfilePic = u.ProfilePic
			}
			if u.Username != "" {
				snippets[i].User.Name = u.Username
			}
			if u.Role != "" {
				snippets[i].User.Role = u.Role
			}
		}
	}
}
