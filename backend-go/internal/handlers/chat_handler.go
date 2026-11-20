package handlers

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	gorilla "github.com/gorilla/websocket"

	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
	"reviewpedia-backend/internal/websocket"
)

var upgrader = gorilla.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow cross-origin WebSocket connections from frontend
	},
}

// ChatHandler handles WebSocket connections and REST endpoints for real-time chat.
type ChatHandler struct {
	svc       *services.ChatService
	hub       *websocket.Hub
	jwtSecret string
}

// NewChatHandler constructs a new ChatHandler.
func NewChatHandler(svc *services.ChatService, hub *websocket.Hub, jwtSecret string) *ChatHandler {
	return &ChatHandler{
		svc:       svc,
		hub:       hub,
		jwtSecret: jwtSecret,
	}
}

// RegisterChatGroupRoutes mounts the chat REST endpoints and optionally WebSocket onto a RouterGroup.
func RegisterChatGroupRoutes(r *gin.RouterGroup, svc *services.ChatService, hub *websocket.Hub, jwtSecret ...string) {
	secret := ""
	if len(jwtSecret) > 0 {
		secret = jwtSecret[0]
	}
	h := NewChatHandler(svc, hub, secret)
	db := svc.GetDB()

	r.GET("/ws", h.HandleWebSocket)

	// Protected REST routes
	r.GET("/conversations", middleware.RequireAuth(secret, db), h.GetConversations)
	r.POST("/conversations", middleware.RequireAuth(secret, db), h.CreateOrGetConversation)
	r.DELETE("/conversations/:conversationId", middleware.RequireAuth(secret, db), h.DeleteConversation)
	r.PUT("/conversations/:conversationId/read", middleware.RequireAuth(secret, db), h.MarkConversationAsRead)

	r.GET("/unread-count", middleware.RequireAuth(secret, db), h.GetUnreadCount)

	r.GET("/messages/:conversationId", middleware.RequireAuth(secret, db), h.GetMessages)
	r.POST("/messages", middleware.RequireAuth(secret, db), h.SendMessage)
	r.DELETE("/messages/:messageId", middleware.RequireAuth(secret, db), h.DeleteMessage)

	r.POST("/upload", middleware.RequireAuth(secret, db), h.UploadChatMedia)
}

// RegisterRoutes is a method on ChatHandler for mounting onto a RouterGroup.
func (h *ChatHandler) RegisterRoutes(r *gin.RouterGroup) {
	RegisterChatGroupRoutes(r, h.svc, h.hub, h.jwtSecret)
}

// RegisterChatRoutes mounts both the root /ws upgrade route and /api/chat/* REST routes.
func RegisterChatRoutes(router gin.IRoutes, svc *services.ChatService, hub *websocket.Hub, jwtSecret string) {
	h := NewChatHandler(svc, hub, jwtSecret)

	router.GET("/ws", h.HandleWebSocket)

	// If engine or router can create groups, mount under /api/chat
	type groupRouter interface {
		Group(relativePath string, handlers ...gin.HandlerFunc) *gin.RouterGroup
	}

	if gr, ok := router.(groupRouter); ok {
		chatGroup := gr.Group("/api/chat")
		RegisterChatGroupRoutes(chatGroup, svc, hub, jwtSecret)
	}
}

// extractToken retrieves the JWT string from query param ?token=, cookie, or Authorization header.
func (h *ChatHandler) extractToken(c *gin.Context) string {
	if token := c.Query("token"); token != "" {
		return token
	}
	if cookie, err := c.Cookie("token"); err == nil && cookie != "" {
		return cookie
	}
	authHeader := c.GetHeader("Authorization")
	if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimPrefix(authHeader, "Bearer ")
	}
	return ""
}

// getUserID extracts the authenticated user's ID from the Gin context.
func getUserID(c *gin.Context) string {
	if id, exists := c.Get("userId"); exists {
		if s, ok := id.(string); ok && s != "" {
			return s
		}
	}
	if id, exists := c.Get("id"); exists {
		if s, ok := id.(string); ok && s != "" {
			return s
		}
	}
	if user, exists := c.Get("user"); exists {
		if claims, ok := user.(*services.Claims); ok && claims.UserID != "" {
			return claims.UserID
		}
	}
	return ""
}

// HandleWebSocket upgrades the incoming HTTP request to a WebSocket connection after verifying JWT.
func (h *ChatHandler) HandleWebSocket(c *gin.Context) {
	token := h.extractToken(c)
	if token == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"error":   "Access denied. No token provided.",
		})
		return
	}

	claims, err := services.ValidateToken(token, h.jwtSecret)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"error":   "Invalid token.",
		})
		return
	}

	if db := h.svc.GetDB(); db != nil {
		liveUser, err := middleware.ResolveLiveUser(c.Request.Context(), db, claims.UserID)
		if err != nil || liveUser == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "Account not found.",
			})
			return
		}
		if liveUser.IsBanned {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"banned":  true,
				"error":   "Your account has been banned.",
			})
			return
		}
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("chat websocket upgrade error: %v", err)
		return
	}

	client := websocket.NewClient(h.hub, conn, claims.UserID)
	h.hub.Register(client)

	go client.WritePump()
	client.ReadPump()
}

// GetConversations returns all conversations with unread counts and populated participants for the authenticated user.
func (h *ChatHandler) GetConversations(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	conversations, err := h.svc.GetConversations(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"conversations": conversations,
	})
}

// CreateOrGetConversation finds or creates an atomic conversation between the current user and the specified target user.
func (h *ChatHandler) CreateOrGetConversation(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	var body struct {
		TargetUsername string `json:"targetUsername" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "targetUsername is required"}})
		return
	}

	conv, err := h.svc.CreateOrGetConversation(c.Request.Context(), userID, body.TargetUsername)
	if err != nil {
		if errors.Is(err, services.ErrUserNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "User not found"}})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":      true,
		"conversation": conv,
	})
}

// DeleteConversation deletes a conversation and all its messages + media.
func (h *ChatHandler) DeleteConversation(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	conversationID := c.Param("conversationId")
	if conversationID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "conversationId is required"}})
		return
	}

	err := h.svc.DeleteConversation(c.Request.Context(), conversationID, userID)
	if err != nil {
		if errors.Is(err, services.ErrConversationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Conversation not found"}})
			return
		}
		if errors.Is(err, services.ErrUnauthorizedChat) {
			c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"message": "Not authorized to delete this conversation"}})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Conversation deleted successfully",
	})
}

// MarkConversationAsRead marks all unread incoming messages in a conversation as read.
func (h *ChatHandler) MarkConversationAsRead(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	conversationID := c.Param("conversationId")
	if conversationID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "conversationId is required"}})
		return
	}

	markedCount, err := h.svc.MarkConversationAsRead(c.Request.Context(), conversationID, userID)
	if err != nil {
		if errors.Is(err, services.ErrConversationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Conversation not found"}})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":     true,
		"markedCount": markedCount,
	})
}

// GetUnreadCount returns total unread messages count across all user's conversations.
func (h *ChatHandler) GetUnreadCount(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	unreadCount, err := h.svc.GetUnreadCount(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":     true,
		"unreadCount": unreadCount,
	})
}

// GetMessages returns all messages for a specific conversation and automatically marks unread messages as read.
func (h *ChatHandler) GetMessages(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	conversationID := c.Param("conversationId")
	if conversationID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "conversationId is required"}})
		return
	}

	messages, err := h.svc.GetMessages(c.Request.Context(), conversationID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"messages": messages,
	})
}

// SendMessage handles sending a message (text, media, location) to a conversation.
func (h *ChatHandler) SendMessage(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	var body struct {
		ConversationID string                  `json:"conversationId" binding:"required"`
		Text           string                  `json:"text"`
		MediaURL       string                  `json:"mediaUrl"`
		MediaType      string                  `json:"mediaType"`
		MediaSize      int64                   `json:"mediaSize"`
		ReceiverID     string                  `json:"receiverId"`
		Location       *models.MessageLocation `json:"location"`
	}

	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "conversationId is required"}})
		return
	}

	msg, err := h.svc.SendMessage(
		c.Request.Context(),
		body.ConversationID,
		userID,
		body.Text,
		body.MediaURL,
		body.MediaType,
		body.MediaSize,
		body.Location,
		body.ReceiverID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": msg,
	})
}

// DeleteMessage deletes a single message and cleans up its media from Cloudinary.
func (h *ChatHandler) DeleteMessage(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	messageID := c.Param("messageId")
	if messageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "messageId is required"}})
		return
	}

	res, err := h.svc.DeleteMessage(c.Request.Context(), messageID, userID)
	if err != nil {
		if errors.Is(err, services.ErrMessageNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "Message not found"}})
			return
		}
		if errors.Is(err, services.ErrUnauthorizedChat) {
			c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"message": "Not authorized to delete this message"}})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"message":        "Message deleted successfully",
		"conversationId": res.ConversationID,
		"newLastMessage": res.NewLastMessage,
	})
}

// UploadChatMedia handles multipart upload of images or videos for chat.
func (h *ChatHandler) UploadChatMedia(c *gin.Context) {
	userID := getUserID(c)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "Unauthorized"}})
		return
	}

	fileHeader, err := c.FormFile("file")
	if err != nil || fileHeader == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "No file uploaded"}})
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "Failed to read uploaded file"}})
		return
	}
	defer file.Close()

	fileBytes, err := io.ReadAll(file)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": "Failed to read file content"}})
		return
	}

	contentType := fileHeader.Header.Get("Content-Type")
	res, err := h.svc.UploadChatMedia(c.Request.Context(), userID, fileHeader.Filename, fileBytes, contentType)
	if err != nil {
		if strings.Contains(err.Error(), "Storage limit reached") {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": err.Error()}})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":   true,
		"mediaUrl":  res.MediaURL,
		"mediaType": res.MediaType,
		"mediaSize": res.MediaSize,
	})
}
