package websocket_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"

	"reviewpedia-backend/internal/websocket"
)

func TestHub_RegisterAndUnregister(t *testing.T) {
	hub := websocket.NewHub()
	go hub.Run()

	client1 := &websocket.Client{
		UserID: "user_123",
		Send:   make(chan []byte, 10),
	}
	client2 := &websocket.Client{
		UserID: "user_123",
		Send:   make(chan []byte, 10),
	}
	client3 := &websocket.Client{
		UserID: "user_456",
		Send:   make(chan []byte, 10),
	}

	hub.Register(client1)
	hub.Register(client2)
	hub.Register(client3)

	time.Sleep(10 * time.Millisecond)

	if !hub.IsUserOnline("user_123") {
		t.Errorf("expected user_123 to be online")
	}
	if !hub.IsUserOnline("user_456") {
		t.Errorf("expected user_456 to be online")
	}
	if hub.IsUserOnline("user_789") {
		t.Errorf("expected user_789 to be offline")
	}
	if count := hub.UserConnectionCount("user_123"); count != 2 {
		t.Errorf("expected user_123 to have 2 connections, got %d", count)
	}

	hub.Unregister(client1)
	time.Sleep(10 * time.Millisecond)

	if !hub.IsUserOnline("user_123") {
		t.Errorf("expected user_123 to still be online with client2")
	}
	if count := hub.UserConnectionCount("user_123"); count != 1 {
		t.Errorf("expected user_123 to have 1 connection, got %d", count)
	}

	hub.Unregister(client2)
	time.Sleep(10 * time.Millisecond)

	if hub.IsUserOnline("user_123") {
		t.Errorf("expected user_123 to be offline after unregistering all clients")
	}
}

func TestHub_BroadcastToUser(t *testing.T) {
	hub := websocket.NewHub()
	go hub.Run()

	c1 := &websocket.Client{UserID: "alice", Send: make(chan []byte, 10)}
	c2 := &websocket.Client{UserID: "alice", Send: make(chan []byte, 10)}
	c3 := &websocket.Client{UserID: "bob", Send: make(chan []byte, 10)}

	hub.Register(c1)
	hub.Register(c2)
	hub.Register(c3)
	time.Sleep(10 * time.Millisecond)

	payload := map[string]interface{}{
		"text":           "Hello Alice",
		"conversationId": "conv_1",
	}

	hub.BroadcastToUser("alice", "receive_message", payload)

	// Both c1 and c2 should receive the wire frame {"event": "...", "data": ...}
	select {
	case msg := <-c1.Send:
		var frame websocket.WSFrame
		if err := json.Unmarshal(msg, &frame); err != nil {
			t.Fatalf("failed to parse frame: %v", err)
		}
		if frame.Event != "receive_message" {
			t.Errorf("expected event 'receive_message', got '%s'", frame.Event)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("c1 timed out waiting for message")
	}

	select {
	case msg := <-c2.Send:
		var frame websocket.WSFrame
		if err := json.Unmarshal(msg, &frame); err != nil {
			t.Fatalf("failed to parse frame: %v", err)
		}
		if frame.Event != "receive_message" {
			t.Errorf("expected event 'receive_message', got '%s'", frame.Event)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("c2 timed out waiting for message")
	}

	// bob should not receive anything
	select {
	case msg := <-c3.Send:
		t.Fatalf("unexpected message delivered to bob: %s", string(msg))
	default:
		// expected
	}
}

func TestWebSocketClient_EchoAndLifecycle(t *testing.T) {
	hub := websocket.NewHub()
	go hub.Run()

	upgrader := gorilla.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Logf("upgrade failed: %v", err)
			return
		}
		client := websocket.NewClient(hub, conn, "test_user")
		hub.Register(client)
		go client.WritePump()
		go client.ReadPump()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	dialer := gorilla.DefaultDialer
	conn, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	time.Sleep(20 * time.Millisecond)
	if !hub.IsUserOnline("test_user") {
		t.Errorf("expected test_user to be online")
	}

	// Send broadcast from hub to test_user
	hub.BroadcastToUser("test_user", "ping_event", map[string]string{"foo": "bar"})

	var frame websocket.WSFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("failed to read JSON from client: %v", err)
	}
	if frame.Event != "ping_event" {
		t.Errorf("expected event 'ping_event', got '%s'", frame.Event)
	}

	// Close client connection and verify unregister
	_ = conn.Close()
	time.Sleep(50 * time.Millisecond)

	if hub.IsUserOnline("test_user") {
		t.Errorf("expected test_user to be offline after client disconnect")
	}
}

func TestWebSocketClient_RapidSequentialMessagesSeparateFrames(t *testing.T) {
	hub := websocket.NewHub()
	go hub.Run()

	upgrader := gorilla.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Logf("upgrade failed: %v", err)
			return
		}
		client := websocket.NewClient(hub, conn, "rapid_user")
		hub.Register(client)
		go client.WritePump()
		go client.ReadPump()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := gorilla.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	time.Sleep(20 * time.Millisecond)

	// Send two events back-to-back immediately, exactly like SendMessage sends receive_message + unread_count_update
	hub.BroadcastToUser("rapid_user", "receive_message", map[string]string{"text": "msg1"})
	hub.BroadcastToUser("rapid_user", "unread_count_update", map[string]string{"conv": "c1"})

	// First frame must be valid JSON for receive_message
	var frame1 websocket.WSFrame
	if err := conn.ReadJSON(&frame1); err != nil {
		t.Fatalf("failed to read frame 1 as valid JSON: %v", err)
	}
	if frame1.Event != "receive_message" {
		t.Errorf("expected frame 1 event 'receive_message', got '%s'", frame1.Event)
	}

	// Second frame must be valid JSON for unread_count_update
	var frame2 websocket.WSFrame
	if err := conn.ReadJSON(&frame2); err != nil {
		t.Fatalf("failed to read frame 2 as valid JSON: %v", err)
	}
	if frame2.Event != "unread_count_update" {
		t.Errorf("expected frame 2 event 'unread_count_update', got '%s'", frame2.Event)
	}
}

func TestWebSocketClient_MultilinePing(t *testing.T) {
	hub := websocket.NewHub()
	go hub.Run()

	upgrader := gorilla.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := websocket.NewClient(hub, conn, "multiline_user")
		hub.Register(client)
		go client.WritePump()
		go client.ReadPump()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := gorilla.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	// Send multiline JSON ping
	multilinePing := "{\n  \"event\": \"ping\",\n  \"data\": \"hello\\nworld\"\n}\n"
	if err := conn.WriteMessage(gorilla.TextMessage, []byte(multilinePing)); err != nil {
		t.Fatalf("failed to write multiline message: %v", err)
	}

	var pongFrame websocket.WSFrame
	if err := conn.ReadJSON(&pongFrame); err != nil {
		t.Fatalf("failed to read pong: %v", err)
	}
	if pongFrame.Event != "pong" {
		t.Errorf("expected event 'pong', got '%s'", pongFrame.Event)
	}
}
