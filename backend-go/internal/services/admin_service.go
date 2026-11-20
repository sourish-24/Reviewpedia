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
	"reviewpedia-backend/internal/websocket"
)

var ErrForbiddenAction = errors.New("forbidden")

// AdminUserCounts holds global counts of real registered accounts broken down by role and ban status.
type AdminUserCounts struct {
	Total     int64 `json:"total"`
	User      int64 `json:"user"`
	Moderator int64 `json:"moderator"`
	Admin     int64 `json:"admin"`
	B2B       int64 `json:"b2b"`
	Banned    int64 `json:"banned"`
}

// ListUsersResult represents a paginated list of users returned to the Admin Panel.
type ListUsersResult struct {
	Success    bool            `json:"success"`
	Users      []models.User   `json:"users"`
	Total      int64           `json:"total"`
	Page       int             `json:"page"`
	TotalPages int             `json:"totalPages"`
	Counts     AdminUserCounts `json:"counts"`
}

// AdminService handles user directory queries, moderator assignment, banning, and account deletion.
type AdminService struct {
	db        *mongo.Database
	usersColl *mongo.Collection
	authSvc   *AuthService
	hub       *websocket.Hub
}

// NewAdminService constructs an AdminService.
func NewAdminService(db *mongo.Database, authSvc *AuthService, hub *websocket.Hub) *AdminService {
	return &AdminService{
		db:        db,
		usersColl: db.Collection("users"),
		authSvc:   authSvc,
		hub:       hub,
	}
}

// ListUsers returns paginated real registered users from the `users` collection.
// Scraped reviews live in `reviews` and are never included or counted as users.
func (s *AdminService) ListUsers(ctx context.Context, search, roleFilter string, page, limit int) (*ListUsersResult, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 15
	} else if limit > 100 {
		limit = 100
	}
	skip := int64((page - 1) * limit)

	// Base filter ensures only real registered accounts with an email address are counted
	realAccountsCondition := bson.M{
		"email": bson.M{"$exists": true, "$ne": ""},
	}
	filter := bson.M{
		"email": bson.M{"$exists": true, "$ne": ""},
	}

	if trimmedSearch := strings.TrimSpace(search); trimmedSearch != "" {
		escaped := regexp.QuoteMeta(trimmedSearch)
		rgx := bson.M{"$regex": escaped, "$options": "i"}
		filter["$or"] = []bson.M{
			{"username": rgx},
			{"email": rgx},
		}
	}

	trimmedRole := strings.TrimSpace(roleFilter)
	switch trimmedRole {
	case models.RoleUser, models.RoleModerator, models.RoleAdmin, models.RoleB2B:
		filter["role"] = trimmedRole
	case "banned":
		filter["isBanned"] = true
	}

	findOpts := options.Find().
		SetProjection(bson.M{"password": 0}).
		SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).
		SetSkip(skip).
		SetLimit(int64(limit))

	cursor, err := s.usersColl.Find(ctx, filter, findOpts)
	if err != nil {
		return nil, fmt.Errorf("failed querying users: %w", err)
	}
	defer cursor.Close(ctx)

	var users []models.User
	if err := cursor.All(ctx, &users); err != nil {
		return nil, fmt.Errorf("failed decoding users: %w", err)
	}
	if users == nil {
		users = []models.User{}
	}

	totalMatching, err := s.usersColl.CountDocuments(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("failed counting matching users: %w", err)
	}

	counts, err := s.computeCounts(ctx, realAccountsCondition)
	if err != nil {
		return nil, err
	}

	totalPages := int(math.Max(1, math.Ceil(float64(totalMatching)/float64(limit))))

	return &ListUsersResult{
		Success:    true,
		Users:      users,
		Total:      totalMatching,
		Page:       page,
		TotalPages: totalPages,
		Counts:     counts,
	}, nil
}

func (s *AdminService) computeCounts(ctx context.Context, baseFilter bson.M) (AdminUserCounts, error) {
	var counts AdminUserCounts

	pipeline := mongo.Pipeline{
		bson.D{{Key: "$match", Value: baseFilter}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$role"},
			{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
		}}},
	}

	cur, err := s.usersColl.Aggregate(ctx, pipeline)
	if err != nil {
		return counts, fmt.Errorf("failed aggregating role counts: %w", err)
	}
	defer cur.Close(ctx)

	type roleGroup struct {
		Role  string `bson:"_id"`
		Count int64  `bson:"count"`
	}
	var groups []roleGroup
	if err := cur.All(ctx, &groups); err == nil {
		for _, g := range groups {
			counts.Total += g.Count
			switch g.Role {
			case models.RoleUser:
				counts.User = g.Count
			case models.RoleModerator:
				counts.Moderator = g.Count
			case models.RoleAdmin:
				counts.Admin = g.Count
			case models.RoleB2B:
				counts.B2B = g.Count
			}
		}
	}

	bannedFilter := bson.M{
		"email":    bson.M{"$exists": true, "$ne": ""},
		"isBanned": true,
	}
	bannedCount, err := s.usersColl.CountDocuments(ctx, bannedFilter)
	if err == nil {
		counts.Banned = bannedCount
	}

	return counts, nil
}

// SetUserRole promotes a user to moderator or demotes a moderator back to user.
func (s *AdminService) SetUserRole(ctx context.Context, targetID, role, currentUserID string) (*models.User, error) {
	if role != models.RoleModerator && role != models.RoleUser {
		return nil, fmt.Errorf("%w: Role must be either \"moderator\" or \"user\".", ErrBadRequest)
	}

	oid, err := bson.ObjectIDFromHex(strings.TrimSpace(targetID))
	if err != nil {
		return nil, fmt.Errorf("%w: Invalid user ID.", ErrBadRequest)
	}

	var target models.User
	if err := s.usersColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&target); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, fmt.Errorf("%w: User not found.", ErrNotFound)
		}
		return nil, err
	}

	if target.ID.Hex() == currentUserID {
		return nil, fmt.Errorf("%w: You cannot change your own role.", ErrForbiddenAction)
	}
	if target.Role == models.RoleAdmin {
		return nil, fmt.Errorf("%w: Cannot change another admin's role.", ErrForbiddenAction)
	}

	now := time.Now().UTC()
	target.Role = role
	target.UpdatedAt = now

	_, err = s.usersColl.UpdateOne(ctx, bson.M{"_id": target.ID}, bson.M{
		"$set": bson.M{
			"role":      role,
			"updatedAt": now,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed updating user role: %w", err)
	}

	return &target, nil
}

// SetUserBanStatus bans or unbans a non-admin account and terminates active WebSocket connections on ban.
func (s *AdminService) SetUserBanStatus(ctx context.Context, targetID string, banned bool, reason string, currentUserID string) (*models.User, error) {
	oid, err := bson.ObjectIDFromHex(strings.TrimSpace(targetID))
	if err != nil {
		return nil, fmt.Errorf("%w: Invalid user ID.", ErrBadRequest)
	}

	var target models.User
	if err := s.usersColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&target); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, fmt.Errorf("%w: User not found.", ErrNotFound)
		}
		return nil, err
	}

	if target.ID.Hex() == currentUserID {
		return nil, fmt.Errorf("%w: You cannot ban or unban yourself.", ErrForbiddenAction)
	}
	if target.Role == models.RoleAdmin {
		return nil, fmt.Errorf("%w: Cannot ban an admin account.", ErrForbiddenAction)
	}

	now := time.Now().UTC()
	var update bson.M
	if banned {
		cleanReason := strings.TrimSpace(reason)
		target.IsBanned = true
		target.BanReason = cleanReason
		target.BannedAt = &now
		target.UpdatedAt = now
		update = bson.M{
			"$set": bson.M{
				"isBanned":  true,
				"banReason": cleanReason,
				"bannedAt":  now,
				"updatedAt": now,
			},
		}
	} else {
		target.IsBanned = false
		target.BanReason = ""
		target.BannedAt = nil
		target.UpdatedAt = now
		update = bson.M{
			"$set": bson.M{
				"isBanned":  false,
				"updatedAt": now,
			},
			"$unset": bson.M{
				"banReason": "",
				"bannedAt":  "",
			},
		}
	}

	if _, err := s.usersColl.UpdateOne(ctx, bson.M{"_id": target.ID}, update); err != nil {
		return nil, fmt.Errorf("failed updating ban status: %w", err)
	}

	if banned && s.hub != nil {
		s.hub.DisconnectUser(target.ID.Hex())
	}

	return &target, nil
}

// DeleteUser permanently deletes a non-admin account and cascades deletion across all their content.
func (s *AdminService) DeleteUser(ctx context.Context, targetID, currentUserID string) (string, error) {
	oid, err := bson.ObjectIDFromHex(strings.TrimSpace(targetID))
	if err != nil {
		return "", fmt.Errorf("%w: Invalid user ID.", ErrBadRequest)
	}

	var target models.User
	if err := s.usersColl.FindOne(ctx, bson.M{"_id": oid}).Decode(&target); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return "", fmt.Errorf("%w: User not found.", ErrNotFound)
		}
		return "", err
	}

	if target.ID.Hex() == currentUserID {
		return "", fmt.Errorf("%w: You cannot delete your own account from the admin panel.", ErrForbiddenAction)
	}
	if target.Role == models.RoleAdmin {
		return "", fmt.Errorf("%w: Cannot delete an admin account.", ErrForbiddenAction)
	}

	if s.hub != nil {
		s.hub.DisconnectUser(target.ID.Hex())
	}

	if err := s.authSvc.DeleteUserByID(ctx, target.ID.Hex()); err != nil {
		return "", err
	}

	return target.Username, nil
}
