package websocket

import (
	"encoding/json"
	"log"
	"sync"
)

// WSFrame represents the standard wire format JSON frame for WebSocket events: {"event": "...", "data": ...}
type WSFrame struct {
	Event string      `json:"event"`
	Data  interface{} `json:"data"`
}

// Hub maintains the set of active clients grouped by UserID and broadcasts events.
type Hub struct {
	mu sync.RWMutex

	// Registered clients mapped by UserID -> Set of *Client
	clients map[string]map[*Client]bool
}

// NewHub creates and returns an initialized Hub.
func NewHub() *Hub {
	return &Hub{
		clients: make(map[string]map[*Client]bool),
	}
}

// Run is a lightweight no-op lifecycle hook kept for backward compatibility with callers invoking `go hub.Run()`.
// Client registration, unregistration, and broadcasting are fully thread-safe and directly synchronized via h.mu.
func (h *Hub) Run() {
}

// Register adds a client under its UserID. Thread-safe.
func (h *Hub) Register(client *Client) {
	if client == nil || client.UserID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	userClients, exists := h.clients[client.UserID]
	if !exists {
		userClients = make(map[*Client]bool)
		h.clients[client.UserID] = userClients
	}
	userClients[client] = true
}

// Unregister removes a client, closes its send channel safely, and cleans up empty user maps. Thread-safe.
func (h *Hub) Unregister(client *Client) {
	if client == nil || client.UserID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if userClients, exists := h.clients[client.UserID]; exists {
		if _, ok := userClients[client]; ok {
			delete(userClients, client)
			if len(userClients) == 0 {
				delete(h.clients, client.UserID)
			}
			client.CloseSend()
		}
	}
}

// DisconnectUser terminates all active WebSocket connections for a user (used when banned or deleted).
func (h *Hub) DisconnectUser(userID string) {
	if h == nil || userID == "" {
		return
	}
	h.mu.Lock()
	userClients, exists := h.clients[userID]
	if exists {
		delete(h.clients, userID)
	}
	h.mu.Unlock()

	for client := range userClients {
		if client.Conn != nil {
			_ = client.Conn.Close()
		}
		client.CloseSend()
	}
}

// BroadcastToUser sends a wire frame {"event": event, "data": data} to all active connections for the given UserID. Thread-safe.
func (h *Hub) BroadcastToUser(userID string, event string, data interface{}) {
	if userID == "" {
		return
	}
	frame := WSFrame{
		Event: event,
		Data:  data,
	}
	bytes, err := json.Marshal(frame)
	if err != nil {
		log.Printf("websocket hub: failed to marshal frame for user %s: %v", userID, err)
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	if userClients, exists := h.clients[userID]; exists {
		for client := range userClients {
			select {
			case client.Send <- bytes:
			default:
				// Buffer full, drop non-blocking
			}
		}
	}
}

// IsUserOnline returns true if the user has at least one active WebSocket connection.
func (h *Hub) IsUserOnline(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	userClients, exists := h.clients[userID]
	return exists && len(userClients) > 0
}

// UserConnectionCount returns the count of active connections for the user.
func (h *Hub) UserConnectionCount(userID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients[userID])
}

// GetOnlineUsers returns the slice of user IDs currently connected.
func (h *Hub) GetOnlineUsers() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	users := make([]string, 0, len(h.clients))
	for uid, cs := range h.clients {
		if len(cs) > 0 {
			users = append(users, uid)
		}
	}
	return users
}
