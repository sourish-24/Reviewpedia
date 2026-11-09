package websocket

import (
	"bytes"
	"encoding/json"
	"log"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
)

const (
	// writeWait is the time allowed to write a message to the peer.
	writeWait = 10 * time.Second

	// pongWait is the time allowed to read the next pong message from the peer.
	pongWait = 60 * time.Second

	// pingPeriod sends pings to peer with this period. Must be less than pongWait.
	pingPeriod = (pongWait * 9) / 10

	// maxMessageSize is the maximum message size allowed from peer.
	maxMessageSize = 512 * 1024
)

// Client represents a connected WebSocket peer authenticated for a specific UserID.
type Client struct {
	Hub    *Hub
	Conn   *gorilla.Conn
	UserID string
	Send   chan []byte

	closeConnOnce sync.Once
	closeSendOnce sync.Once
}

// NewClient creates an initialized Client for an established WebSocket connection.
func NewClient(hub *Hub, conn *gorilla.Conn, userID string) *Client {
	return &Client{
		Hub:    hub,
		Conn:   conn,
		UserID: userID,
		Send:   make(chan []byte, 256),
	}
}

// Close closes the underlying network connection safely and idempotently.
func (c *Client) Close() {
	c.closeConnOnce.Do(func() {
		if c.Conn != nil {
			_ = c.Conn.Close()
		}
	})
}

// CloseSend closes the Send channel safely and idempotently.
func (c *Client) CloseSend() {
	c.closeSendOnce.Do(func() {
		if c.Send != nil {
			close(c.Send)
		}
	})
}

// ReadPump pumps messages from the websocket connection to the hub and handles heartbeats.
func (c *Client) ReadPump() {
	defer func() {
		c.Hub.Unregister(c)
		c.Close()
	}()

	c.Conn.SetReadLimit(maxMessageSize)
	_ = c.Conn.SetReadDeadline(time.Now().Add(pongWait))
	c.Conn.SetPongHandler(func(string) error {
		_ = c.Conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		_, message, err := c.Conn.ReadMessage()
		if err != nil {
			if gorilla.IsUnexpectedCloseError(err, gorilla.CloseGoingAway, gorilla.CloseAbnormalClosure, gorilla.CloseNormalClosure) {
				log.Printf("websocket read error: %v", err)
			}
			break
		}
		message = bytes.TrimSpace(bytes.Replace(message, []byte{'\n'}, []byte{' '}, -1))
		if len(message) == 0 {
			continue
		}

		// Handle client-side events like {"event": "ping"}
		var frame WSFrame
		if err := json.Unmarshal(message, &frame); err == nil {
			if frame.Event == "ping" {
				pongBytes, _ := json.Marshal(WSFrame{Event: "pong", Data: "pong"})
				select {
				case c.Send <- pongBytes:
				default:
				}
			}
		}
	}
}

// WritePump pumps messages from the send channel to the websocket connection.
func (c *Client) WritePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.Close()
	}()

	for {
		select {
		case message, ok := <-c.Send:
			if !ok {
				// The hub closed the channel.
				if c.Conn != nil {
					_ = c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
					_ = c.Conn.WriteMessage(gorilla.CloseMessage, []byte{})
				}
				return
			}

			if c.Conn == nil {
				return
			}
			_ = c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
			w, err := c.Conn.NextWriter(gorilla.TextMessage)
			if err != nil {
				return
			}
			_, _ = w.Write(message)

			// Add queued chat messages to the current websocket frame
			n := len(c.Send)
			for i := 0; i < n; i++ {
				_, _ = w.Write([]byte{'\n'})
				_, _ = w.Write(<-c.Send)
			}

			if err := w.Close(); err != nil {
				return
			}
		case <-ticker.C:
			if c.Conn == nil {
				return
			}
			_ = c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.Conn.WriteMessage(gorilla.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
