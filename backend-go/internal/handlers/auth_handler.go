package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/services"
)

// AuthHandler holds the dependencies for authentication HTTP endpoints.
type AuthHandler struct {
	svc *services.AuthService
}

// NewAuthHandler creates a new AuthHandler.
func NewAuthHandler(svc *services.AuthService) *AuthHandler {
	return &AuthHandler{svc: svc}
}

// RegisterRoutes mounts all authentication endpoints onto the provided router group.
func RegisterRoutes(r *gin.RouterGroup, svc *services.AuthService) {
	h := NewAuthHandler(svc)
	jwtSecret := svc.Config().JWTSecret
	db := svc.DB()

	r.POST("/send-signup-otp", h.SendSignupOtp)
	r.POST("/register", h.Register)
	r.POST("/login", h.Login)
	r.POST("/logout", h.Logout)
	r.GET("/me", middleware.OptionalAuth(jwtSecret, db), h.GetMe)
	r.GET("/user/:username", h.GetUserByUsername)
	r.POST("/send-email-update-otp", middleware.RequireAuth(jwtSecret, db), h.SendEmailUpdateOtp)
	r.PUT("/profile", middleware.RequireAuth(jwtSecret, db), h.UpdateProfile)
	r.DELETE("/account", middleware.RequireAuth(jwtSecret, db), h.DeleteAccount)
	r.POST("/send-forgot-password-otp", h.SendForgotPasswordOtp)
	r.POST("/reset-password", h.ResetPassword)
}

// RegisterAuthRoutes is an alias for RegisterRoutes.
func RegisterAuthRoutes(r *gin.RouterGroup, svc *services.AuthService) {
	RegisterRoutes(r, svc)
}

func (h *AuthHandler) isProduction(c *gin.Context) bool {
	return h.svc.Config().GinMode == "release" || c.Request.TLS != nil
}

func (h *AuthHandler) setTokenCookie(c *gin.Context, token string) {
	isProd := h.isProduction(c)
	if isProd {
		c.SetSameSite(http.SameSiteNoneMode)
	} else {
		c.SetSameSite(http.SameSiteLaxMode)
	}
	c.SetCookie("token", token, 7*24*3600, "/", "", isProd, true)
}

func (h *AuthHandler) clearTokenCookie(c *gin.Context) {
	isProd := h.isProduction(c)
	if isProd {
		c.SetSameSite(http.SameSiteNoneMode)
	} else {
		c.SetSameSite(http.SameSiteLaxMode)
	}
	c.SetCookie("token", "", -1, "/", "", isProd, true)
}

// SendSignupOtp godoc
// POST /api/auth/send-signup-otp
func (h *AuthHandler) SendSignupOtp(c *gin.Context) {
	var req struct {
		Email    string `json:"email"`
		Username string `json:"username"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request body"})
		return
	}

	cleanEmail := strings.ToLower(strings.TrimSpace(req.Email))
	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "A valid email address is required"})
		return
	}
	if len(strings.TrimSpace(req.Username)) < 2 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Username must be at least 2 characters"})
		return
	}

	err := h.svc.SendSignupOtp(c.Request.Context(), cleanEmail, req.Username)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Verification code sent to " + cleanEmail,
	})
}

// Register godoc
// POST /api/auth/register
func (h *AuthHandler) Register(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
		OTP      string `json:"otp"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request payload"})
		return
	}

	if req.OTP == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Email verification code is required"})
		return
	}

	user, token, err := h.svc.Register(c.Request.Context(), req.Username, req.Email, req.Password, req.OTP)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	h.setTokenCookie(c, token)
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"token":   token,
		"user":    user,
	})
}

// Login godoc
// POST /api/auth/login
func (h *AuthHandler) Login(c *gin.Context) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request payload"})
		return
	}

	user, token, err := h.svc.Login(c.Request.Context(), req.Email, req.Password)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "banned") {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "banned": true, "error": err.Error()})
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "error": err.Error()})
		return
	}

	h.setTokenCookie(c, token)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"token":   token,
		"user":    user,
	})
}

// Logout godoc
// POST /api/auth/logout
func (h *AuthHandler) Logout(c *gin.Context) {
	h.clearTokenCookie(c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Logged out successfully",
	})
}

// GetMe godoc
// GET /api/auth/me (optionalAuth)
func (h *AuthHandler) GetMe(c *gin.Context) {
	if c.GetBool("isBanned") {
		h.clearTokenCookie(c)
		msg := "Your account has been banned."
		if reason := c.GetString("banReason"); reason != "" {
			msg += " Reason: " + reason
		}
		c.JSON(http.StatusOK, gin.H{"success": false, "user": nil, "banned": true, "error": msg})
		return
	}

	userId := c.GetString("userId")
	if userId == "" {
		c.JSON(http.StatusOK, gin.H{"success": false, "user": nil})
		return
	}

	user, err := h.svc.GetUserByID(c.Request.Context(), userId)
	if err != nil || user == nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "user": nil})
		return
	}
	if user.IsBanned {
		h.clearTokenCookie(c)
		c.JSON(http.StatusOK, gin.H{"success": false, "user": nil, "banned": true, "error": "Your account has been banned."})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"user":    user,
	})
}

// GetUserByUsername godoc
// GET /api/auth/user/:username
func (h *AuthHandler) GetUserByUsername(c *gin.Context) {
	username := c.Param("username")
	if username == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Username parameter required"})
		return
	}

	user, err := h.svc.GetUserByUsername(c.Request.Context(), username)
	if err != nil {
		if errors.Is(err, errors.New("User not found")) || strings.Contains(err.Error(), "not found") {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "User not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": err.Error()})
		return
	}

	type publicUserView struct {
		ID         string `json:"id"`
		IDHex      string `json:"_id"`
		Username   string `json:"username"`
		Email      string `json:"email"`
		Role       string `json:"role"`
		IsBanned   bool   `json:"isBanned"`
		ProfilePic string `json:"profilePic"`
		CreatedAt  string `json:"createdAt"`
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"user": publicUserView{
			ID:         user.ID.Hex(),
			IDHex:      user.ID.Hex(),
			Username:   user.Username,
			Email:      user.Email,
			Role:       user.Role,
			IsBanned:   user.IsBanned,
			ProfilePic: user.ProfilePic,
			CreatedAt:  user.CreatedAt.Format("2006-01-02T15:04:05.000Z"),
		},
	})
}

// SendEmailUpdateOtp godoc
// POST /api/auth/send-email-update-otp (requireAuth)
func (h *AuthHandler) SendEmailUpdateOtp(c *gin.Context) {
	userId := c.GetString("userId")

	var req struct {
		NewEmail string `json:"newEmail"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request payload"})
		return
	}

	cleanEmail := strings.ToLower(strings.TrimSpace(req.NewEmail))
	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "A valid new email address is required"})
		return
	}

	err := h.svc.SendEmailUpdateOtp(c.Request.Context(), userId, cleanEmail)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Verification code sent to " + cleanEmail,
	})
}

// UpdateProfile godoc
// PUT /api/auth/profile (requireAuth)
func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	userId := c.GetString("userId")

	var updateReq services.ProfileUpdateRequest
	// Support JSON payload or Form fields
	if strings.Contains(c.GetHeader("Content-Type"), "application/json") {
		if err := c.ShouldBindJSON(&updateReq); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid JSON payload"})
			return
		}
	} else {
		updateReq.Username = c.PostForm("username")
		updateReq.Email = c.PostForm("email")
		updateReq.OTP = c.PostForm("otp")
		updateReq.ProfilePic = c.PostForm("profilePic")
	}

	user, token, err := h.svc.UpdateProfile(c.Request.Context(), userId, updateReq)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	h.setTokenCookie(c, token)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"token":   token,
		"user":    user,
	})
}

// DeleteAccount godoc
// DELETE /api/auth/account (requireAuth)
func (h *AuthHandler) DeleteAccount(c *gin.Context) {
	userId := c.GetString("userId")

	var req struct {
		Email string `json:"email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Email) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Email confirmation is required"})
		return
	}

	err := h.svc.DeleteAccount(c.Request.Context(), userId, req.Email)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	h.clearTokenCookie(c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Account deleted successfully",
	})
}

// SendForgotPasswordOtp godoc
// POST /api/auth/send-forgot-password-otp
func (h *AuthHandler) SendForgotPasswordOtp(c *gin.Context) {
	var req struct {
		Email string `json:"email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request payload"})
		return
	}

	cleanEmail := strings.ToLower(strings.TrimSpace(req.Email))
	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "A valid email address is required"})
		return
	}

	err := h.svc.SendForgotPasswordOtp(c.Request.Context(), cleanEmail)
	if err != nil {
		if strings.Contains(err.Error(), "No account found") || strings.Contains(err.Error(), "not found") {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "No account found with this email address"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Password reset code sent to " + cleanEmail,
	})
}

// ResetPassword godoc
// POST /api/auth/reset-password
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req struct {
		Email       string `json:"email"`
		OTP         string `json:"otp"`
		NewPassword string `json:"newPassword"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request payload"})
		return
	}

	cleanEmail := strings.ToLower(strings.TrimSpace(req.Email))
	if cleanEmail == "" || !strings.Contains(cleanEmail, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "A valid email address is required"})
		return
	}
	if req.OTP == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Verification code is required"})
		return
	}
	if len(req.NewPassword) < 6 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "New password must be at least 6 characters long"})
		return
	}

	user, token, err := h.svc.ResetPassword(c.Request.Context(), cleanEmail, req.OTP, req.NewPassword)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	h.setTokenCookie(c, token)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"token":   token,
		"user":    user,
		"message": "Password reset successfully",
	})
}
