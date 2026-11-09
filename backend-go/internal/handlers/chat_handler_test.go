package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gorilla "github.com/gorilla/websocket"
	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/handlers"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
	"reviewpedia-backend/internal/websocket"
)

func setupTestChatHandler(t *testing.T) (*gin.Engine, *services.ChatService, *websocket.Hub, string, string, models.User, models.User, func()) {
	gin.SetMode(gin.TestMode)

	for _, p := range []string{"../../../backend/.env", "../../backend/.env", "../backend/.env", ".env"} {
		if _, err := os.Stat(p); err == nil {
			_ = godotenv.Load(p)
			break
		}
	}
	mongoURI := os.Getenv("MONGODB_URI")
	if mongoURI == "" {
		t.Skip("skipping test: MONGODB_URI not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	testDBName := "reviewpedia_test_chathandler_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/image/upload") {
			_, _ = w.Write([]byte(`{
				"secure_url": "https://res.cloudinary.com/testcloud/image/upload/reviewpedia_chat/handler_test.jpg",
				"bytes": 50000,
				"resource_type": "image",
				"public_id": "reviewpedia_chat/handler_test"
			}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/destroy") {
			_, _ = w.Write([]byte(`{"result": "ok"}`))
			return
		}
		http.NotFound(w, r)
	}))

	mediaSvc := services.NewMediaService("testcloud", "mock_key", "mock_secret")
	mediaSvc.SetBaseURL(mockCloudinary.URL + "/v1_1/testcloud")

	hub := websocket.NewHub()
	go hub.Run()

	chatSvc := services.NewChatService(db, mediaSvc, hub)

	jwtSecret := "test_chat_secret_key_123456789012"

	// Seed 2 users
	u1OID := bson.NewObjectID()
	u2OID := bson.NewObjectID()
	user1 := models.User{
		ID:         u1OID,
		Username:   "handler_user1",
		Email:      "user1@test.com",
		Role:       "user",
		ProfilePic: "https://example.com/pic1.jpg",
	}
	user2 := models.User{
		ID:         u2OID,
		Username:   "handler_user2",
		Email:      "user2@test.com",
		Role:       "user",
		ProfilePic: "https://example.com/pic2.jpg",
	}
	_, _ = db.Collection("users").InsertOne(ctx, user1)
	_, _ = db.Collection("users").InsertOne(ctx, user2)

	token1, _ := services.GenerateToken(&user1, jwtSecret)

	router := gin.New()
	handlers.RegisterChatRoutes(router, chatSvc, hub, jwtSecret)

	cleanup := func() {
		mockCloudinary.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = db.Drop(cleanCtx)
		_ = db.Client().Disconnect(cleanCtx)
	}

	return router, chatSvc, hub, jwtSecret, token1, user1, user2, cleanup
}

func TestChatHandler_WebSocketUpgrade(t *testing.T) {
	router, _, hub, _, token1, user1, _, cleanup := setupTestChatHandler(t)
	defer cleanup()

	server := httptest.NewServer(router)
	defer server.Close()

	// 1. Unauthenticated request to /ws returns 401
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	_, resp, err := gorilla.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		t.Fatalf("expected dial without token to fail")
	}
	if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 Unauthorized, got %d", resp.StatusCode)
	}

	// 2. Authenticated request with query parameter ?token=...
	authedWSURL := wsURL + "?token=" + token1
	conn, resp, err := gorilla.DefaultDialer.Dial(authedWSURL, nil)
	if err != nil {
		t.Fatalf("authenticated dial failed: %v", err)
	}
	defer conn.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Errorf("expected 101 Switching Protocols, got %d", resp.StatusCode)
	}

	time.Sleep(20 * time.Millisecond)
	if !hub.IsUserOnline(user1.ID.Hex()) {
		t.Errorf("expected user1 to be online in hub")
	}

	// Broadcast an event and ensure client receives frame
	hub.BroadcastToUser(user1.ID.Hex(), "test_broadcast", map[string]string{"msg": "hi"})
	var frame websocket.WSFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("failed to read JSON frame: %v", err)
	}
	if frame.Event != "test_broadcast" {
		t.Errorf("expected event 'test_broadcast', got '%s'", frame.Event)
	}
}

func TestChatHandler_RESTEndpoints(t *testing.T) {
	router, _, _, _, token1, _, user2, cleanup := setupTestChatHandler(t)
	defer cleanup()

	// 1. Create or get conversation
	reqBody := `{"targetUsername": "handler_user2"}`
	req, _ := http.NewRequest(http.MethodPost, "/api/chat/conversations", strings.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token1)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
	var convRes struct {
		Success      bool `json:"success"`
		Conversation struct {
			ID           string                   `json:"_id"`
			Participants []models.ChatParticipant `json:"participants"`
		} `json:"conversation"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &convRes)
	convID := convRes.Conversation.ID
	if convID == "" {
		t.Fatalf("expected non-empty conversation id")
	}

	// 2. Send message
	msgBody := fmt.Sprintf(`{"conversationId": "%s", "text": "Hello REST", "receiverId": "%s"}`, convID, user2.ID.Hex())
	req, _ = http.NewRequest(http.MethodPost, "/api/chat/messages", strings.NewReader(msgBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token1)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK sending message, got %d: %s", w.Code, w.Body.String())
	}
	var msgRes struct {
		Success bool `json:"success"`
		Message struct {
			ID   string `json:"_id"`
			Text string `json:"text"`
		} `json:"message"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &msgRes)
	messageID := msgRes.Message.ID

	// 3. Get messages
	req, _ = http.NewRequest(http.MethodGet, "/api/chat/messages/"+convID, nil)
	req.Header.Set("Authorization", "Bearer "+token1)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK getting messages, got %d", w.Code)
	}

	// 4. Mark read
	req, _ = http.NewRequest(http.MethodPut, "/api/chat/conversations/"+convID+"/read", nil)
	req.Header.Set("Authorization", "Bearer "+token1)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK marking read, got %d", w.Code)
	}

	// 5. Upload chat media
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	part, _ := writer.CreateFormFile("file", "test.jpg")
	_, _ = part.Write([]byte("fake-file-content"))
	_ = writer.Close()

	req, _ = http.NewRequest(http.MethodPost, "/api/chat/upload", &b)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token1)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK uploading media, got %d: %s", w.Code, w.Body.String())
	}

	// 6. Delete message
	req, _ = http.NewRequest(http.MethodDelete, "/api/chat/messages/"+messageID, nil)
	req.Header.Set("Authorization", "Bearer "+token1)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK deleting message, got %d", w.Code)
	}

	// 7. Delete conversation
	req, _ = http.NewRequest(http.MethodDelete, "/api/chat/conversations/"+convID, nil)
	req.Header.Set("Authorization", "Bearer "+token1)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK deleting conversation, got %d", w.Code)
	}
}
