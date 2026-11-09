# Design Document: Reviewpedia Full Go Backend Migration

**Date:** 2026-11-09  
**Status:** Draft (Awaiting Builder Check & Human Approval)  
**Author:** Pair Programming Agent & User  
**Target Architecture:** Golang 1.27+ with Gin / Mongo-Driver / Native WebSockets / Google GenAI SDK  

---

## 1. Intent & Context

Reviewpedia is a hyperlocal, geo-indexed product review platform featuring user reviews, interactive map exploration (Uber H3 hexagons), TikTok-style video snippets, real-time 1-on-1 direct messaging, and an autonomous B2B AI Sales Agent pipeline.

The existing Node.js/Express backend suffers from:
- Excessive memory consumption (~200–300 MB idle/process), limiting cost-effective scaling on free/cheap hosting tiers ($0–$5/mo).
- Complete lack of database indexes on critical collections (notably `messages` has zero indexes, causing unindexed collection scans on every chat interaction).
- N+1 query patterns and unpaginated bulk transfers (e.g., fetching 500 reviews and client-side filtering).
- Storage quota and Cloudinary media leaks during deletion.
- Dead scripts, hackathon dummy hardcodes, and duplicate auth/secret handlers.

The goal is to replace the Node.js backend with an idiomatic, highly efficient, single-binary Golang backend that drastically reduces memory footprint (<30 MB), provides sub-50ms response times, enforces database indexes, modernizes real-time messaging, and purges technical debt.

---

## 2. Goals, Non-Goals & Anti-Goals

### Goals
1. **Single-Binary Go Backend:** Build a clean, modular Go backend replacing all Node.js Express endpoints:
   - `/api/auth/*`: Registration, login, logout, profile update, account deletion, OTP email verification via Resend.
   - `/api/reviews/*`: CRUD, Cloudinary upload, comments & threaded replies, likes, link preview metadata scraping, purchase info.
   - `/api/snippets/*`: Video snippet CRUD, embedded/subdocument comments, view count increments, Cloudinary video upload.
   - `/api/chat/*`: Conversations, message history, media uploads, unread counts, read receipts.
   - `/api/agents/*`: B2B Prospecting, Deal Intelligence, and Hexagon Summary agents powered by Google Gemini.
2. **Native WebSocket Real-Time Chat:** Replace `socket.io` with standard Go WebSockets (`gorilla/websocket` or `coder/websocket`). Update the React frontend (`ChatContext.jsx`) to connect over native WebSockets while preserving all messaging and typing/read events.
3. **Database Performance & Indexing:** Enforce mandatory MongoDB indexes on startup:
   - `messages`: `{ conversationId: 1, createdAt: 1 }`, `{ conversationId: 1, sender: 1, read: 1 }`
   - `conversations`: `{ participants: 1 }`, `{ updatedAt: -1 }`
   - `reviews`: `{ "location.h3Index": 1 }`, `{ "product.category": 1 }`, `{ "user.id": 1 }`, text index on `{ "product.name", "product.brand", "review.text", "location.city" }`
   - `comments`: `{ reviewId: 1, createdAt: -1 }`, `{ parentId: 1 }`
   - `emailotps`: `{ email: 1, purpose: 1 }`, TTL index on `createdAt` (600s)
   - `users`: `{ username: 1 }` (unique), `{ email: 1 }` (unique)
4. **Pagination & Query Optimization:**
   - Introduce cursor/limit pagination for `/api/reviews`, `/api/chat/messages/:id`, and `/api/snippets`.
   - Add `/api/reviews/my` or `/api/reviews?user=<id>` so the frontend stops fetching all 500 reviews to filter in the browser.
5. **Storage & Quota Leak Resolution:**
   - On snippet deletion, decrement `totalMediaBytes` and delete Cloudinary video assets (fixing the leak in Node).
   - Perform Cloudinary deletion in parallel using Go goroutines instead of serial loops.
6. **Dead Code & Waste Cleanup:**
   - Archive/remove `backend/scratch/`, root `tmp-test.js`, and hardcoded hackathon dummy email overrides.
   - Enforce environment variable validation (require `JWT_SECRET`, `MONGODB_URI`, `CLOUDINARY_*`, `RESEND_API_KEY`, `GEMINI_API_KEY`).

### Non-Goals
- Full rewrite of the React frontend: Keep all UI components, styles, and views intact. Only update API call patterns and `ChatContext.jsx` socket handling.
- Changing database provider: MongoDB Atlas remains the primary database.
- Replacing external cloud services: Cloudinary remains media storage; Resend remains transactional email; Google Gemini remains LLM provider.

### Anti-Goals
- Introducing heavyweight ORMs that mask query mechanics or cause hidden allocations.
- Breaking backwards compatibility with existing MongoDB documents or frontend contract shapes.
- Introducing complex multi-service infrastructure (e.g. running separate microservices for chat or AI). Everything remains in one efficient Go application.

---

## 3. Approaches Evaluated

| Approach | Architecture | Memory / Cost | Complexity | Trade-Off / Decision |
|---|---|---|---|---|
| **Approach 1: Full Clean Go Backend** *(Selected)* | Single Go binary + Native WebSockets + Go GenAI SDK | ~15–30 MB RAM ($0–$5/mo VPS or free container) | Medium | Replaces Node completely, modernizes chat protocol, cleans all debt. Maximum long-term performance. |
| **Approach 2: Hybrid (Go API + Node Chat/AI)** | Go for REST + Node.js microservice for Socket.io and Gemini | ~250 MB RAM | High (2 runtimes to deploy & route) | Avoids changing frontend socket transport, but requires managing two services and dual deployment configs. Dropped. |
| **Approach 3: Node.js In-Place Optimization** | Optimize Express, add indexes, fix leaks, keep Node.js | ~200+ MB RAM | Low | Fixes queries but retains Node memory overhead and single-threaded event loop latency under traffic. Dropped. |

---

## 4. Detailed Technical Architecture

### 4.1 Go Directory & Package Layout
```
backend/
├── cmd/
│   └── server/
│       └── main.go              # Entrypoint, server initialization, graceful shutdown
├── internal/
│   ├── config/                  # Environment variables & configuration parsing
│   ├── database/                # MongoDB connection pool & index initialization
│   ├── models/                  # Domain structs (User, Review, Snippet, Message, Conversation, etc.)
│   ├── repository/              # MongoDB data access layer (queries, aggregations, indexes)
│   ├── services/                # Business logic, Cloudinary client, Resend email client, Gemini client
│   │   ├── auth_service.go
│   │   ├── review_service.go
│   │   ├── snippet_service.go
│   │   ├── chat_service.go
│   │   ├── agent_service.go
│   │   └── media_service.go     # Cloudinary upload/delete
│   ├── handlers/                # HTTP route handlers (Gin / Chi)
│   │   ├── auth_handler.go
│   │   ├── review_handler.go
│   │   ├── snippet_handler.go
│   │   ├── chat_handler.go
│   │   └── agent_handler.go
│   ├── middleware/              # JWT auth, CORS, error handling, rate limiting
│   ├── websocket/               # Hub, Client, room management (user-specific rooms for chat)
│   └── utils/                   # Password hashing (bcrypt), OTP generation, link metadata scraper
├── go.mod
├── go.sum
└── Dockerfile                   # Multi-stage lightweight scratch/alpine build (~25MB image)
```

### 4.2 Key Technology Selections
- **HTTP Framework:** `github.com/gin-gonic/gin` (high performance, built-in recovery/logging, easy JSON/multipart binding).
- **MongoDB Driver:** `go.mongodb.org/mongo-driver/v2` (official, high throughput, connection pooling).
- **WebSocket Library:** `github.com/gorilla/websocket` (stable, battle-tested, standard idiomatic Go).
- **Authentication:** `github.com/golang-jwt/jwt/v5` + `golang.org/x/crypto/bcrypt`.
- **Email:** HTTP client integration with Resend REST API (`https://api.resend.com/emails`).
- **Cloudinary:** Cloudinary Go SDK (`github.com/cloudinary/cloudinary-go/v2`) or signed REST API for upload/destroy.
- **AI Agents:** `google.golang.org/genai` (official Google GenAI SDK for Go).
- **Geo-Indexing:** Uber H3 Go bindings (`github.com/uber/h3-go/v3` or pure Go H3 port) for `latLngToCell(lat, lng, 9)`.

### 4.3 WebSocket Transport & Compatibility Layer
- **Handshake Authentication:** The native WebSocket endpoint (`/ws`) authenticates during the HTTP upgrade handshake via JWT token passed in the `?token=` query parameter or `token` cookie. The connection is mapped directly to the verified `userID` without requiring an unauthenticated in-band `join` message.
- **Envelope Structure:** Client/server frames use a standardized envelope:
  ```json
  {
    "event": "receive_message",
    "data": { ... }
  }
  ```
- **Frontend Drop-In Compatibility Adapter:** Rather than rewriting UI component hierarchies in `ChatApp.jsx` and `ChatWindow.jsx`, we implement a lightweight native WebSocket client (`src/utils/wsClient.js`) exporting an API with `.on(event, handler)`, `.off(event, handler)`, and `.emit(event, data)`. Both `ChatApp.jsx` and `ChatContext.jsx` simply swap `import { io } from 'socket.io-client'` for the native client, keeping component state and UI completely untouched.

### 4.4 Feed & Map Strategy (No Map Pagination)
- **Flat Review Feed for Map Pins:** As seen in the application's map view, all reviews in the region are clustered into geo-pins (e.g. Andal/Durgapur clusters). Therefore, `GET /api/reviews` will **not** paginate map data; it returns the complete list of reviews as a flat JSON array `[]`, preserving all map pin and H3 cluster rendering.
- **Speed & Scale without Map Breaking:**
  - High performance is achieved via MongoDB compound indexes on `location.h3Index`, `location.city`, and `product.category`, reducing query latency from hundreds of milliseconds to single-digit milliseconds.
  - High-efficiency Go BSON/JSON serialization eliminates Node.js memory churn when returning review lists.
- **Dedicated Profile Endpoint:** Add `GET /api/reviews/my` (or `?user=<id>`) so the user's profile view fetches only their own reviews directly from the database, eliminating the need for `App.jsx` to download all global reviews just to filter locally.
- **Where Pagination Applies:** Pagination (`cursor`/`limit`) will only be used for chat message history (`/api/chat/messages/:id`), where scrolling backwards through long conversations benefits from chunking.

### 4.5 B2B Agent Email Dispatch
- Remove the hardcoded boAt duplicate email blast from `triggerProspecting`.
- If `demoEmail` is provided in the request payload (from `AgentBox.jsx`), the agent dispatches the intelligence report to that address. If omitted, it routes to the brand's contact email.
- If Resend returns an unverified domain error (common on free-tier sandbox API keys), the agent logs the outreach to MongoDB with status `simulated` and returns the generated content gracefully rather than throwing a 500 error.

### 4.4 Data Model & Schema Consistency
- Retain exact MongoDB field names and types (e.g. `_id` as BSON ObjectID, `location.h3Index` as String, `product.name`, etc.) so existing database data is 100% compatible.
- All JSON tags on Go structs will match the current Express output (`id`, `user.profilePic`, `commentsCount`, etc.).

---

## 5. Migration Strategy & Zero Downtime Transition

1. **Step 1: Scaffolding & Shared Infrastructure**
   - Initialize `go.mod`, configuration loading, MongoDB connection, and automatic index registration.
2. **Step 2: Core Domain Implementation**
   - Auth service & middleware (JWT, OTP, bcrypt).
   - Review service & Handlers (CRUD, pagination, H3, Cloudinary integration).
   - Snippet service & Handlers (video CRUD, embedded comments, quota tracking).
3. **Step 3: Real-Time Chat & WebSocket Hub**
   - Go WebSocket Hub implementation.
   - Conversation & Message handlers with indexed queries.
   - Frontend `ChatContext.jsx` native WebSocket adapter.
4. **Step 4: AI Agents & Metadata Fetcher**
   - Metadata fetcher in Go with size limits and SSRF protection.
   - B2B Agents using Google GenAI SDK (removing dummy overrides).
5. **Step 5: Dead Code Removal & Final Verification**
   - Remove `backend/scratch/`, unneeded test files, and legacy Node scripts.
   - Verify frontend functionality against the Go backend end-to-end.

---

## 6. What Is Left to the Builder
- Choosing between CGo `uber/h3-go` vs pure Go H3 calculation library.
- Specific multipart chunk buffering thresholds for Cloudinary uploads.
- Exact unit and integration test coverage for handler endpoints.
