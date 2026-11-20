package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
)

// SnippetHandler handles HTTP endpoints for video snippets, comments, views, and likes.
type SnippetHandler struct {
	svc *services.SnippetService
}

// NewSnippetHandler creates a new SnippetHandler.
func NewSnippetHandler(svc *services.SnippetService) *SnippetHandler {
	return &SnippetHandler{svc: svc}
}

// RegisterSnippetRoutes mounts all snippet endpoints on the router group.
func RegisterSnippetRoutes(r *gin.RouterGroup, svc *services.SnippetService, jwtSecret ...string) {
	secret := ""
	if len(jwtSecret) > 0 {
		secret = jwtSecret[0]
	}

	h := NewSnippetHandler(svc)
	db := svc.UsersCollection().Database()

	r.GET("", middleware.OptionalAuth(secret, db), h.GetSnippets)
	r.GET("/", middleware.OptionalAuth(secret, db), h.GetSnippets)
	r.GET("/:id", middleware.OptionalAuth(secret, db), h.GetSnippetByID)

	r.POST("", middleware.RequireAuth(secret, db), h.CreateSnippet)
	r.POST("/", middleware.RequireAuth(secret, db), h.CreateSnippet)
	r.POST("/:id/like", middleware.RequireAuth(secret, db), h.ToggleLikeSnippet)
	r.POST("/:id/view", h.IncrementView)
	r.DELETE("/:id", middleware.RequireAuth(secret, db), h.DeleteSnippet)

	// Comments
	r.GET("/:id/comments", middleware.OptionalAuth(secret, db), h.GetComments)
	r.POST("/:id/comments", middleware.RequireAuth(secret, db), h.AddComment)
	r.POST("/:id/comments/:commentId/like", middleware.RequireAuth(secret, db), h.ToggleLikeComment)
	r.DELETE("/:id/comments/:commentId", middleware.RequireAuth(secret, db), h.DeleteComment)
}

// RegisterRoutes is a method on SnippetHandler for convenience.
func (h *SnippetHandler) RegisterRoutes(r *gin.RouterGroup, jwtSecret string) {
	RegisterSnippetRoutes(r, h.svc, jwtSecret)
}

// GetSnippets returns all snippets matching search and/or category filters.
// IMPORTANT CONSTRAINT: Returns a flat JSON array `[]`, NEVER wrapped in an envelope.
func (h *SnippetHandler) GetSnippets(c *gin.Context) {
	category := c.Query("category")
	search := c.Query("search")

	limit := 50
	if l := c.Query("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	skip := 0
	if s := c.Query("skip"); s != "" {
		if parsed, err := strconv.Atoi(s); err == nil && parsed >= 0 {
			skip = parsed
		}
	}

	currentUserID := c.GetString("userId")
	if currentUserID == "" {
		currentUserID = c.GetString("id")
	}

	snippets, err := h.svc.GetSnippets(c.Request.Context(), category, search, skip, limit, currentUserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch snippets"})
		return
	}

	c.JSON(http.StatusOK, snippets)
}

// GetSnippetByID returns a single snippet with full author details and computed fields.
func (h *SnippetHandler) GetSnippetByID(c *gin.Context) {
	id := c.Param("id")
	currentUserID := c.GetString("userId")
	if currentUserID == "" {
		currentUserID = c.GetString("id")
	}

	snippet, err := h.svc.GetSnippetByID(c.Request.Context(), id, currentUserID)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Snippet not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch snippet"})
		return
	}

	c.JSON(http.StatusOK, snippet)
}

// CreateSnippet processes multipart video upload, validates duration and quota, and creates a snippet.
func (h *SnippetHandler) CreateSnippet(c *gin.Context) {
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("id")
	}
	username := c.GetString("username")

	file, fileHeader, err := c.Request.FormFile("video")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A video file is required to create a snippet"})
		return
	}
	defer file.Close()

	fileBytes, err := io.ReadAll(file)
	if err != nil || len(fileBytes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A video file is required to create a snippet"})
		return
	}

	contentType := fileHeader.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "video/mp4"
	}

	uploadedFile := services.UploadedFile{
		Filename:    fileHeader.Filename,
		ContentType: contentType,
		Data:        fileBytes,
		Size:        fileHeader.Size,
	}
	if uploadedFile.Size <= 0 {
		uploadedFile.Size = int64(len(fileBytes))
	}

	var input services.CreateSnippetInput

	// Support JSON metadata in "data" form field (used by PostSnippetModal.jsx)
	if dataField := c.PostForm("data"); dataField != "" {
		var shadow struct {
			Product struct {
				Name         string  `json:"name"`
				Brand        string  `json:"brand"`
				Category     string  `json:"category"`
				Rating       float64 `json:"rating"`
				PurchaseLink string  `json:"purchaseLink"`
			} `json:"product"`
			ProductName  string  `json:"productName"`
			Brand        string  `json:"brand"`
			Category     string  `json:"category"`
			Rating       float64 `json:"rating"`
			PurchaseLink string  `json:"purchaseLink"`
			Caption      string  `json:"caption"`
			Duration     float64 `json:"duration"`
		}
		if err := json.Unmarshal([]byte(dataField), &shadow); err == nil {
			name := shadow.Product.Name
			if name == "" {
				name = shadow.ProductName
			}
			brand := shadow.Product.Brand
			if brand == "" {
				brand = shadow.Brand
			}
			category := shadow.Product.Category
			if category == "" {
				category = shadow.Category
			}
			rating := shadow.Product.Rating
			if rating == 0 {
				rating = shadow.Rating
			}
			purchaseLink := shadow.Product.PurchaseLink
			if purchaseLink == "" {
				purchaseLink = shadow.PurchaseLink
			}

			input.Product = models.SnippetProduct{
				Name:         name,
				Brand:        brand,
				Category:     category,
				Rating:       rating,
				PurchaseLink: purchaseLink,
			}
			input.Caption = shadow.Caption
			input.Duration = shadow.Duration
		}
	} else {
		// Fallback to direct form fields
		rating, _ := strconv.ParseFloat(c.PostForm("rating"), 64)
		duration, _ := strconv.ParseFloat(c.PostForm("duration"), 64)

		input.Product = models.SnippetProduct{
			Name:         c.PostForm("productName"),
			Brand:        c.PostForm("brand"),
			Category:     c.PostForm("category"),
			Rating:       rating,
			PurchaseLink: c.PostForm("purchaseLink"),
		}
		if input.Product.Name == "" {
			input.Product.Name = c.PostForm("name")
		}
		input.Caption = c.PostForm("caption")
		input.Duration = duration
	}

	// Validate product name
	if strings.TrimSpace(input.Product.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Product name is required"})
		return
	}

	// Validate rating
	if input.Product.Rating < 1 || input.Product.Rating > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A valid rating between 1 and 5 is required"})
		return
	}

	// Validate duration (<= 62s)
	if input.Duration > 62 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Snippet videos must be 60 seconds or under"})
		return
	}

	snippet, err := h.svc.CreateSnippet(c.Request.Context(), input, uploadedFile, userID, username)
	if err != nil {
		if errors.Is(err, services.ErrBadRequest) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
			return
		}
		if strings.Contains(err.Error(), "Storage limit reached") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Storage limit reached! You have reached your 128 MB media upload limit."})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, snippet)
}

// ToggleLikeSnippet toggles user's like on a snippet.
func (h *SnippetHandler) ToggleLikeSnippet(c *gin.Context) {
	id := c.Param("id")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("id")
	}

	res, err := h.svc.ToggleLikeSnippet(c.Request.Context(), id, userID)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Snippet not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, res)
}

// IncrementView increments the view count for a snippet atomically.
func (h *SnippetHandler) IncrementView(c *gin.Context) {
	id := c.Param("id")

	err := h.svc.IncrementView(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Snippet not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// DeleteSnippet removes snippet, decrements user storage, and deletes Cloudinary video asset.
func (h *SnippetHandler) DeleteSnippet(c *gin.Context) {
	id := c.Param("id")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("id")
	}
	username := c.GetString("username")
	canModerate := isModOrAdmin(c)

	err := h.svc.DeleteSnippet(c.Request.Context(), id, userID, username, canModerate)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Snippet not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to delete this snippet"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Snippet deleted successfully"})
}

// GetComments retrieves all comments for a snippet.
func (h *SnippetHandler) GetComments(c *gin.Context) {
	id := c.Param("id")

	comments, err := h.svc.GetComments(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Snippet not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, comments)
}

// AddComment adds an embedded comment or reply to a snippet.
func (h *SnippetHandler) AddComment(c *gin.Context) {
	id := c.Param("id")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("id")
	}
	username := c.GetString("username")

	var req struct {
		Text     string `json:"text"`
		ParentID string `json:"parentId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid comment payload"})
		return
	}

	if strings.TrimSpace(req.Text) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Comment text cannot be empty"})
		return
	}

	comment, err := h.svc.AddComment(c.Request.Context(), id, req.Text, req.ParentID, userID, username)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Snippet not found"})
			return
		}
		if errors.Is(err, services.ErrBadRequest) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, comment)
}

// ToggleLikeComment toggles like on an embedded comment.
func (h *SnippetHandler) ToggleLikeComment(c *gin.Context) {
	id := c.Param("id")
	commentID := c.Param("commentId")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("id")
	}

	res, err := h.svc.ToggleLikeComment(c.Request.Context(), id, commentID, userID)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Comment not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"likes":   res.Likes,
	})
}

// DeleteComment deletes an embedded comment and all its nested replies.
func (h *SnippetHandler) DeleteComment(c *gin.Context) {
	id := c.Param("id")
	commentID := c.Param("commentId")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("id")
	}
	username := c.GetString("username")
	canModerate := isModOrAdmin(c)

	remaining, err := h.svc.DeleteComment(c.Request.Context(), id, commentID, userID, username, canModerate)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Comment not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to delete this comment"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"comments":      remaining,
		"commentsCount": len(remaining),
	})
}
