package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
	"reviewpedia-backend/internal/utils"
)

func isModOrAdmin(c *gin.Context) bool {
	role := c.GetString("role")
	return role == models.RoleAdmin || role == models.RoleModerator
}

// ReviewHandler handles HTTP endpoints for reviews, likes, comments, and media.
type ReviewHandler struct {
	svc *services.ReviewService
}

// NewReviewHandler constructs a new ReviewHandler instance.
func NewReviewHandler(svc *services.ReviewService) *ReviewHandler {
	return &ReviewHandler{svc: svc}
}

// RegisterReviewRoutes mounts all review endpoints onto the provided Gin router group.
func RegisterReviewRoutes(r *gin.RouterGroup, svc *services.ReviewService, jwtSecret string) {
	h := NewReviewHandler(svc)
	db := svc.UsersCollection().Database()

	r.GET("", middleware.OptionalAuth(jwtSecret, db), h.GetReviews)
	r.GET("/", middleware.OptionalAuth(jwtSecret, db), h.GetReviews)
	r.GET("/my", middleware.RequireAuth(jwtSecret, db), h.GetMyReviews)

	r.POST("/fetch-metadata", middleware.RequireAuth(jwtSecret, db), h.GetLinkMetadata)

	r.GET("/:id", h.GetReviewByID)
	r.POST("", middleware.RequireAuth(jwtSecret, db), h.CreateReview)
	r.POST("/", middleware.RequireAuth(jwtSecret, db), h.CreateReview)
	r.PUT("/:id", middleware.RequireAuth(jwtSecret, db), h.UpdateReview)
	r.DELETE("/:id", middleware.RequireAuth(jwtSecret, db), h.DeleteReview)
	r.POST("/:id/like", middleware.RequireAuth(jwtSecret, db), h.ToggleLikeReview)
	r.PATCH("/:id/purchase-info", middleware.RequireAuth(jwtSecret, db), h.UpdatePurchaseInfo)

	// Comments
	r.GET("/:id/comments", h.GetComments)
	r.POST("/:id/comments", middleware.RequireAuth(jwtSecret, db), h.AddComment)
	r.POST("/:id/comments/:commentId/like", middleware.RequireAuth(jwtSecret, db), h.ToggleLikeComment)
	r.DELETE("/:id/comments/:commentId", middleware.RequireAuth(jwtSecret, db), h.DeleteComment)
}

// RegisterRoutes is an alias method on ReviewHandler for convenience.
func (h *ReviewHandler) RegisterRoutes(r *gin.RouterGroup, jwtSecret string) {
	RegisterReviewRoutes(r, h.svc, jwtSecret)
}

// GetReviews returns all reviews matching search query and/or category.
// IMPORTANT CONSTRAINT: Returns a flat JSON array `[]`, NEVER wrapped in an envelope.
func (h *ReviewHandler) GetReviews(c *gin.Context) {
	search := c.Query("search")
	category := c.Query("category")

	reviews, err := h.svc.GetReviews(c.Request.Context(), search, category)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Always emit a root flat array []
	c.JSON(http.StatusOK, reviews)
}

// GetMyReviews returns only the reviews created by the authenticated user in a flat JSON array.
func (h *ReviewHandler) GetMyReviews(c *gin.Context) {
	userID := c.GetString("userId")
	username := c.GetString("username")

	reviews, err := h.svc.GetMyReviews(c.Request.Context(), userID, username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, reviews)
}

// GetReviewByID returns details of a single review.
func (h *ReviewHandler) GetReviewByID(c *gin.Context) {
	id := c.Param("id")
	rev, err := h.svc.GetReviewByID(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Review not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, rev)
}

// CreateReview handles multipart review creation with attached media files and quota checks.
func (h *ReviewHandler) CreateReview(c *gin.Context) {
	var input services.CreateReviewInput

	// Check for multipart form "data" JSON
	dataField := c.PostForm("data")
	if dataField != "" {
		if err := json.Unmarshal([]byte(dataField), &input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON in form field 'data'"})
			return
		}
	} else if strings.Contains(c.GetHeader("Content-Type"), "application/json") {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON body"})
			return
		}
	}

	// Collect uploaded files
	var uploadedFiles []services.UploadedFile
	if form, err := c.MultipartForm(); err == nil && form != nil {
		for key, headers := range form.File {
			if key == "images" || key == "image" || key == "files" || key == "file" {
				for _, fh := range headers {
					file, err := fh.Open()
					if err != nil {
						continue
					}
					data, err := io.ReadAll(file)
					file.Close()
					if err != nil {
						continue
					}

					contentType := fh.Header.Get("Content-Type")
					uploadedFiles = append(uploadedFiles, services.UploadedFile{
						Filename:    fh.Filename,
						ContentType: contentType,
						Data:        data,
						Size:        int64(len(data)),
					})
				}
			}
		}
	}

	userID := c.GetString("userId")
	username := c.GetString("username")

	rev, err := h.svc.CreateReview(c.Request.Context(), input, uploadedFiles, userID, username)
	if err != nil {
		if strings.Contains(err.Error(), "Storage limit reached") {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, rev)
}

// UpdateReview handles review updates, media removals, and file uploads.
func (h *ReviewHandler) UpdateReview(c *gin.Context) {
	id := c.Param("id")
	var input services.UpdateReviewInput

	dataField := c.PostForm("data")
	if dataField != "" {
		if err := json.Unmarshal([]byte(dataField), &input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON in form field 'data'"})
			return
		}
	} else if strings.Contains(c.GetHeader("Content-Type"), "application/json") {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON body"})
			return
		}
	}

	var uploadedFiles []services.UploadedFile
	if form, err := c.MultipartForm(); err == nil && form != nil {
		for key, headers := range form.File {
			if key == "images" || key == "image" || key == "files" || key == "file" {
				for _, fh := range headers {
					file, err := fh.Open()
					if err != nil {
						continue
					}
					data, err := io.ReadAll(file)
					file.Close()
					if err != nil {
						continue
					}

					contentType := fh.Header.Get("Content-Type")
					uploadedFiles = append(uploadedFiles, services.UploadedFile{
						Filename:    fh.Filename,
						ContentType: contentType,
						Data:        data,
						Size:        int64(len(data)),
					})
				}
			}
		}
	}

	userID := c.GetString("userId")
	username := c.GetString("username")
	canModerate := isModOrAdmin(c)

	rev, err := h.svc.UpdateReview(c.Request.Context(), id, input, uploadedFiles, userID, username, canModerate)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Review not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusForbidden, gin.H{"error": "You are not authorized to edit this review"})
			return
		}
		if strings.Contains(err.Error(), "Storage limit reached") {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, rev)
}

// DeleteReview handles review deletion and media cleanup.
func (h *ReviewHandler) DeleteReview(c *gin.Context) {
	id := c.Param("id")
	userID := c.GetString("userId")
	username := c.GetString("username")
	canModerate := isModOrAdmin(c)

	err := h.svc.DeleteReview(c.Request.Context(), id, userID, username, canModerate)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Review not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusForbidden, gin.H{"error": "You are not authorized to delete this review"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Review deleted successfully",
	})
}

// ToggleLikeReview toggles the authenticated user's like on a review.
func (h *ReviewHandler) ToggleLikeReview(c *gin.Context) {
	id := c.Param("id")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("username")
	}

	res, err := h.svc.ToggleLikeReview(c.Request.Context(), id, userID)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Review not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, res)
}

// UpdatePurchaseInfo updates purchaseLink, purchaseType, and purchaseMeta for a review.
func (h *ReviewHandler) UpdatePurchaseInfo(c *gin.Context) {
	id := c.Param("id")
	var input services.PurchaseInfoInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	userID := c.GetString("userId")
	username := c.GetString("username")
	canModerate := isModOrAdmin(c)

	rev, err := h.svc.UpdatePurchaseInfo(c.Request.Context(), id, input, userID, username, canModerate)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Review not found"})
			return
		}
		if errors.Is(err, services.ErrUnauthorized) {
			c.JSON(http.StatusForbidden, gin.H{"error": "You are not authorized to update this review"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, rev)
}

// GetLinkMetadata returns link preview metadata for a given URL using SSRF-safe scraping.
func (h *ReviewHandler) GetLinkMetadata(c *gin.Context) {
	var body struct {
		URL string `json:"url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.URL) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A valid URL is required"})
		return
	}

	metadata, err := utils.Fetch(body.URL)
	if err != nil || metadata == nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "Could not fetch preview for this link"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"metadata": metadata,
	})
}

// GetComments returns all comments and nested replies for a review in an array.
func (h *ReviewHandler) GetComments(c *gin.Context) {
	id := c.Param("id")
	comments, err := h.svc.GetComments(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Review not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, comments)
}

// AddComment posts a new comment or reply to a review.
func (h *ReviewHandler) AddComment(c *gin.Context) {
	id := c.Param("id")
	var input services.AddCommentInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	userID := c.GetString("userId")
	username := c.GetString("username")
	profilePic := ""
	if claims, exists := c.Get("claims"); exists {
		if cObj, ok := claims.(*services.Claims); ok {
			profilePic = cObj.ProfilePic
		}
	}

	comment, err := h.svc.AddComment(c.Request.Context(), id, input, userID, username, profilePic)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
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

// ToggleLikeComment toggles a like on a comment.
func (h *ReviewHandler) ToggleLikeComment(c *gin.Context) {
	commentID := c.Param("commentId")
	userID := c.GetString("userId")
	if userID == "" {
		userID = c.GetString("username")
	}

	res, err := h.svc.ToggleLikeComment(c.Request.Context(), commentID, userID)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Comment not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, res)
}

// DeleteComment recursively deletes the comment and its descendants.
func (h *ReviewHandler) DeleteComment(c *gin.Context) {
	reviewID := c.Param("id")
	commentID := c.Param("commentId")
	userID := c.GetString("userId")
	username := c.GetString("username")
	canModerate := isModOrAdmin(c)

	err := h.svc.DeleteComment(c.Request.Context(), reviewID, commentID, userID, username, canModerate)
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
		"success": true,
		"message": "Comment deleted successfully",
	})
}
