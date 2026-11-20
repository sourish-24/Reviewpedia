package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

// AdminHandler exposes admin-only endpoints for user listing, moderator management, banning, and account deletion.
type AdminHandler struct {
	svc *services.AdminService
}

// NewAdminHandler creates a new AdminHandler.
func NewAdminHandler(svc *services.AdminService) *AdminHandler {
	return &AdminHandler{svc: svc}
}

// RegisterAdminRoutes mounts all /api/admin routes behind live authentication and admin checks.
func RegisterAdminRoutes(r *gin.RouterGroup, svc *services.AdminService, jwtSecret string, db *mongo.Database) {
	h := NewAdminHandler(svc)
	r.Use(middleware.RequireAuth(jwtSecret, db), middleware.RequireAdmin())

	r.GET("/users", h.ListUsers)
	r.PATCH("/users/:id/role", h.SetUserRole)
	r.PATCH("/users/:id/ban", h.SetUserBanStatus)
	r.DELETE("/users/:id", h.DeleteUser)
}

func respondAdminError(c *gin.Context, err error) {
	msg := err.Error()
	if idx := strings.Index(msg, ": "); idx != -1 && (errors.Is(err, services.ErrBadRequest) || errors.Is(err, services.ErrNotFound) || errors.Is(err, services.ErrForbiddenAction)) {
		msg = msg[idx+2:]
	}

	switch {
	case errors.Is(err, services.ErrBadRequest):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": msg})
	case errors.Is(err, services.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": msg})
	case errors.Is(err, services.ErrForbiddenAction):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "error": msg})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": msg})
	}
}

// ListUsers returns paginated registered users from the `users` collection.
// GET /api/admin/users
func (h *AdminHandler) ListUsers(c *gin.Context) {
	search := c.Query("search")
	role := c.Query("role")

	page := 1
	if p := c.Query("page"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			page = parsed
		}
	}

	limit := 15
	if l := c.Query("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	res, err := h.svc.ListUsers(c.Request.Context(), search, role, page, limit)
	if err != nil {
		respondAdminError(c, err)
		return
	}

	c.JSON(http.StatusOK, res)
}

// SetUserRole promotes a user to moderator or demotes a moderator to user.
// PATCH /api/admin/users/:id/role
func (h *AdminHandler) SetUserRole(c *gin.Context) {
	targetID := c.Param("id")
	currentUserID := c.GetString("userId")

	var body struct {
		Role string `json:"role"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid JSON body."})
		return
	}

	user, err := h.svc.SetUserRole(c.Request.Context(), targetID, body.Role, currentUserID)
	if err != nil {
		respondAdminError(c, err)
		return
	}

	msg := user.Username + " has been removed from Moderator role."
	if user.Role == models.RoleModerator {
		msg = user.Username + " has been promoted to Moderator."
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"user":    user,
		"message": msg,
	})
}

// SetUserBanStatus bans or unbans a user account.
// PATCH /api/admin/users/:id/ban
func (h *AdminHandler) SetUserBanStatus(c *gin.Context) {
	targetID := c.Param("id")
	currentUserID := c.GetString("userId")

	var body struct {
		Banned bool   `json:"banned"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid JSON body."})
		return
	}

	user, err := h.svc.SetUserBanStatus(c.Request.Context(), targetID, body.Banned, body.Reason, currentUserID)
	if err != nil {
		respondAdminError(c, err)
		return
	}

	msg := user.Username + " has been unbanned."
	if body.Banned {
		msg = user.Username + " has been banned."
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"user":    user,
		"message": msg,
	})
}

// DeleteUser permanently removes a user account and all associated content.
// DELETE /api/admin/users/:id
func (h *AdminHandler) DeleteUser(c *gin.Context) {
	targetID := c.Param("id")
	currentUserID := c.GetString("userId")

	username, err := h.svc.DeleteUser(c.Request.Context(), targetID, currentUserID)
	if err != nil {
		respondAdminError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "@" + username + " and all their content have been permanently deleted.",
	})
}
