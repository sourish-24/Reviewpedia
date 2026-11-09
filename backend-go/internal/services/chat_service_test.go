package services_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
	"reviewpedia-backend/internal/websocket"
)

func setupTestChatService(t *testing.T) (*services.ChatService, *websocket.Hub, *services.MediaService, *int32, func()) {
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

	testDBName := "reviewpedia_test_chat_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	// Ensure indexes for message & conversation
	_ = database.EnsureIndexes(ctx, db)

	var deleteCallCount int32
	mockCloudinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/image/upload") || strings.HasSuffix(r.URL.Path, "/video/upload") {
			_, _ = w.Write([]byte(`{
				"secure_url": "https://res.cloudinary.com/testcloud/image/upload/reviewpedia_chat/mock_chat_img.jpg",
				"bytes": 102400,
				"resource_type": "image",
				"public_id": "reviewpedia_chat/mock_chat_img"
			}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/destroy") {
			atomic.AddInt32(&deleteCallCount, 1)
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

	cleanup := func() {
		mockCloudinary.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = db.Drop(cleanCtx)
		_ = db.Client().Disconnect(cleanCtx)
	}

	return chatSvc, hub, mediaSvc, &deleteCallCount, cleanup
}

func TestChatService_ConversationLifecycle(t *testing.T) {
	svc, hub, _, _, cleanup := setupTestChatService(t)
	defer cleanup()

	ctx := context.Background()

	// Seed 2 users
	u1OID := bson.NewObjectID()
	u2OID := bson.NewObjectID()
	userColl := svc.GetDB().Collection("users")

	_, err := userColl.InsertOne(ctx, models.User{
		ID:         u1OID,
		Username:   "alice",
		Email:      "alice@example.com",
		ProfilePic: "https://example.com/alice.jpg",
	})
	if err != nil {
		t.Fatalf("failed to insert alice: %v", err)
	}

	_, err = userColl.InsertOne(ctx, models.User{
		ID:         u2OID,
		Username:   "bob",
		Email:      "bob@example.com",
		ProfilePic: "https://example.com/bob.jpg",
	})
	if err != nil {
		t.Fatalf("failed to insert bob: %v", err)
	}

	// 1. Create or get conversation between alice and bob
	conv, err := svc.CreateOrGetConversation(ctx, u1OID.Hex(), "bob")
	if err != nil {
		t.Fatalf("CreateOrGetConversation failed: %v", err)
	}
	if conv.ID == "" {
		t.Fatalf("expected non-empty conversation ID")
	}
	if len(conv.Participants) != 2 {
		t.Fatalf("expected 2 participants, got %d", len(conv.Participants))
	}

	// Verify raw MongoDB document stores participants as BSON ObjectIDs (not strings)
	convColl := svc.GetDB().Collection("conversations")
	var rawDoc bson.Raw
	convOID, err := bson.ObjectIDFromHex(conv.ID)
	if err != nil {
		t.Fatalf("conv.ID is not valid ObjectID hex: %v", err)
	}
	if err := convColl.FindOne(ctx, bson.M{"_id": convOID}).Decode(&rawDoc); err != nil {
		t.Fatalf("failed to query raw conversation: %v", err)
	}
	partsVal, err := rawDoc.LookupErr("participants")
	if err != nil {
		t.Fatalf("missing participants field in raw BSON: %v", err)
	}
	arr, ok := partsVal.ArrayOK()
	if !ok {
		t.Fatalf("participants is not a BSON array")
	}
	vals, _ := arr.Values()
	for i, v := range vals {
		if _, ok := v.ObjectIDOK(); !ok {
			t.Errorf("expected participant[%d] to be BSON ObjectID, got type %v", i, v.Type)
		}
	}

	// 2. Calling again returns the exact same conversation
	conv2, err := svc.CreateOrGetConversation(ctx, u2OID.Hex(), "alice")
	if err != nil {
		t.Fatalf("second CreateOrGetConversation failed: %v", err)
	}
	if conv2.ID != conv.ID {
		t.Fatalf("expected same conversation ID %s, got %s", conv.ID, conv2.ID)
	}

	// 3. Connect Bob to Hub to receive messages
	bobClient := &websocket.Client{
		UserID: u2OID.Hex(),
		Send:   make(chan []byte, 10),
	}
	hub.Register(bobClient)
	time.Sleep(10 * time.Millisecond)

	// 4. Alice sends message to Bob
	msg, err := svc.SendMessage(ctx, conv.ID, u1OID.Hex(), "Hey Bob!", "", "none", 0, nil, u2OID.Hex())
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}
	if msg.Text != "Hey Bob!" {
		t.Errorf("expected text 'Hey Bob!', got '%s'", msg.Text)
	}
	if msg.Sender.Username != "alice" {
		t.Errorf("expected populated sender username 'alice', got '%s'", msg.Sender.Username)
	}

	// Verify Bob received message via Hub
	select {
	case frameBytes := <-bobClient.Send:
		if !strings.Contains(string(frameBytes), "receive_message") {
			t.Errorf("expected receive_message frame, got %s", string(frameBytes))
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for receive_message on bobClient")
	}

	// 5. Unread count check
	unreadForBob, err := svc.GetUnreadCount(ctx, u2OID.Hex())
	if err != nil {
		t.Fatalf("GetUnreadCount failed: %v", err)
	}
	if unreadForBob != 1 {
		t.Errorf("expected 1 unread message for Bob, got %d", unreadForBob)
	}

	unreadForAlice, err := svc.GetUnreadCount(ctx, u1OID.Hex())
	if err != nil {
		t.Fatalf("GetUnreadCount failed: %v", err)
	}
	if unreadForAlice != 0 {
		t.Errorf("expected 0 unread messages for Alice, got %d", unreadForAlice)
	}

	// 6. GetConversations for Bob includes unreadCount = 1
	convs, err := svc.GetConversations(ctx, u2OID.Hex())
	if err != nil {
		t.Fatalf("GetConversations failed: %v", err)
	}
	if len(convs) != 1 {
		t.Fatalf("expected 1 conversation for Bob, got %d", len(convs))
	}
	if convs[0].UnreadCount != 1 {
		t.Errorf("expected UnreadCount 1 for Bob, got %d", convs[0].UnreadCount)
	}

	// 7. Bob reads messages via GetMessages
	aliceClient := &websocket.Client{
		UserID: u1OID.Hex(),
		Send:   make(chan []byte, 10),
	}
	hub.Register(aliceClient)
	time.Sleep(10 * time.Millisecond)

	messages, err := svc.GetMessages(ctx, conv.ID, u2OID.Hex())
	if err != nil {
		t.Fatalf("GetMessages failed: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}
	if !messages[0].Read {
		t.Errorf("expected message to be marked read after GetMessages")
	}

	// Alice should receive messages_read notification
	select {
	case frameBytes := <-aliceClient.Send:
		if !strings.Contains(string(frameBytes), "messages_read") {
			t.Errorf("expected messages_read frame, got %s", string(frameBytes))
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for messages_read frame on aliceClient")
	}

	// Unread count for Bob should now be 0
	unreadForBob, _ = svc.GetUnreadCount(ctx, u2OID.Hex())
	if unreadForBob != 0 {
		t.Errorf("expected 0 unread messages for Bob after reading, got %d", unreadForBob)
	}
}

func TestChatService_MediaAndDeletion(t *testing.T) {
	svc, _, _, deleteCallCount, cleanup := setupTestChatService(t)
	defer cleanup()

	ctx := context.Background()

	u1OID := bson.NewObjectID()
	u2OID := bson.NewObjectID()
	userColl := svc.GetDB().Collection("users")

	_, _ = userColl.InsertOne(ctx, models.User{
		ID:              u1OID,
		Username:        "charlie",
		Email:           "charlie@example.com",
		TotalMediaBytes: 0,
	})
	_, _ = userColl.InsertOne(ctx, models.User{
		ID:       u2OID,
		Username: "david",
		Email:    "david@example.com",
	})

	conv, err := svc.CreateOrGetConversation(ctx, u1OID.Hex(), "david")
	if err != nil {
		t.Fatalf("CreateOrGetConversation failed: %v", err)
	}

	// 1. Upload chat media
	dummyData := []byte("fake-image-bytes")
	mediaRes, err := svc.UploadChatMedia(ctx, u1OID.Hex(), "chat_photo.jpg", dummyData, "image/jpeg")
	if err != nil {
		t.Fatalf("UploadChatMedia failed: %v", err)
	}
	if mediaRes.MediaType != "image" {
		t.Errorf("expected mediaType image, got %s", mediaRes.MediaType)
	}

	// 2. Send media message
	msg1, err := svc.SendMessage(ctx, conv.ID, u1OID.Hex(), "", mediaRes.MediaURL, "image", mediaRes.MediaSize, nil, u2OID.Hex())
	if err != nil {
		t.Fatalf("SendMessage with media failed: %v", err)
	}

	// Verify user totalMediaBytes was incremented
	var u models.User
	_ = userColl.FindOne(ctx, bson.M{"_id": u1OID}).Decode(&u)
	if u.TotalMediaBytes != mediaRes.MediaSize {
		t.Errorf("expected totalMediaBytes %d, got %d", mediaRes.MediaSize, u.TotalMediaBytes)
	}

	// Send a second text message
	_, err = svc.SendMessage(ctx, conv.ID, u1OID.Hex(), "Second message", "", "none", 0, nil, u2OID.Hex())
	if err != nil {
		t.Fatalf("SendMessage text failed: %v", err)
	}

	// 3. Delete the first media message
	res, err := svc.DeleteMessage(ctx, msg1.ID, u1OID.Hex())
	if err != nil {
		t.Fatalf("DeleteMessage failed: %v", err)
	}
	if res.NewLastMessage != "Second message" {
		t.Errorf("expected NewLastMessage 'Second message', got '%s'", res.NewLastMessage)
	}

	// Verify Cloudinary delete was called
	if atomic.LoadInt32(deleteCallCount) != 1 {
		t.Errorf("expected 1 delete call to Cloudinary, got %d", atomic.LoadInt32(deleteCallCount))
	}

	// Verify totalMediaBytes was decremented back
	_ = userColl.FindOne(ctx, bson.M{"_id": u1OID}).Decode(&u)
	if u.TotalMediaBytes != 0 {
		t.Errorf("expected totalMediaBytes 0 after deletion, got %d", u.TotalMediaBytes)
	}

	// 4. Delete the entire conversation
	err = svc.DeleteConversation(ctx, conv.ID, u1OID.Hex())
	if err != nil {
		t.Fatalf("DeleteConversation failed: %v", err)
	}

	convs, err := svc.GetConversations(ctx, u1OID.Hex())
	if err != nil {
		t.Fatalf("GetConversations failed: %v", err)
	}
	if len(convs) != 0 {
		t.Errorf("expected 0 conversations after deletion, got %d", len(convs))
	}
}
