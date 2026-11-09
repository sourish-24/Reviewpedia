# Go Backend Migration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Completely replace the Node.js/Express backend with a high-performance, single-binary Golang backend that reduces RAM consumption to <30 MB, fixes MongoDB unindexed query bottlenecks and media quota leaks, modernizes chat with native WebSockets, and purges technical debt.

**Architecture:** A modular Go monolith (`cmd/server/main.go`, `internal/handlers`, `internal/services`, `internal/repository`, `internal/models`, `internal/websocket`) interacting with MongoDB Atlas, Cloudinary, Resend, and Google Gemini. Real-time chat uses native WebSockets via a lightweight frontend drop-in adapter (`src/utils/wsClient.js`) that preserves all UI components and event hooks.

**Tech Stack:** Go 1.27+, `github.com/gin-gonic/gin`, `go.mongodb.org/mongo-driver/v2`, `github.com/gorilla/websocket`, `github.com/golang-jwt/jwt/v5`, `golang.org/x/crypto/bcrypt`, `google.golang.org/genai`, React 18, Vite.

**Spec:** [`docs/superpowers/specs/2026-11-09-go-backend-migration-design.md`](file:///c:/Users/musib/OneDrive/Desktop/reviewpedia/docs/superpowers/specs/2026-11-09-go-backend-migration-design.md)

## Global Constraints

- Go binary and tests must run cleanly on `windows/amd64` using `go1.27.2`.
- MongoDB Atlas data models, field names, and BSON ObjectIDs must match the existing database without requiring a data migration.
- `/api/reviews` must return a flat JSON array `[]` by default when requested without pagination params, maintaining full compatibility with `Map.jsx`.
- Real-time chat events must preserve wire event names: `receive_message`, `messages_read`, `message_deleted`.
- Maximum media upload quota per user is enforced at 128 MB (`128 * 1024 * 1024` bytes).
- All secret keys (`JWT_SECRET`, `MONGODB_URI`, `CLOUDINARY_*`, `RESEND_API_KEY`, `GEMINI_API_KEY`) are read from `.env` or system environment; no hardcoded fallback secrets.

## Review Focus

1. **Unindexed MongoDB Queries on Startup:** If MongoDB index creation fails or is skipped, chat queries and review searches will degrade into full table scans. Test: verify indexes are created and verified on database initialization.
2. **WebSocket Handshake Token Rejection:** If an invalid or expired JWT token is passed in `?token=`, the WebSocket upgrade must fail with HTTP 401 and not open a socket. Test: test WebSocket upgrade with valid, invalid, and missing tokens.
3. **Snippet Deletion Storage Quota Leak:** If a user deletes a video snippet, their `totalMediaBytes` must decrement and Cloudinary deletion must be triggered. Test: verify user `totalMediaBytes` decreases upon snippet deletion.
4. **Map JSON Serialization Compatibility:** If `/api/reviews` returns an envelope `{ "reviews": [...] }` instead of a flat array `[...]`, `Map.jsx` will fail `Array.isArray(data)`. Test: verify `GET /api/reviews` without params returns a root JSON array.
5. **SSRF on Metadata Scraping:** If a malicious URL (e.g. `http://localhost`, `http://169.254.169.254`) is sent to `/api/reviews/fetch-metadata`, the server must reject it. Test: verify private IP and loopback addresses are blocked.

---

### Task 1: Scaffolding, Configuration & MongoDB Connection with Index Registration

**Files:**
- Create: `backend-go/go.mod`
- Create: `backend-go/cmd/server/main.go`
- Create: `backend-go/internal/config/config.go`
- Create: `backend-go/internal/database/mongo.go`
- Test: `backend-go/internal/config/config_test.go`
- Test: `backend-go/internal/database/mongo_test.go`

**Interfaces:**
- Produces: `config.Load() (*config.Config, error)`
- Produces: `database.Connect(ctx context.Context, uri, dbName string) (*mongo.Database, error)`
- Produces: `database.EnsureIndexes(ctx context.Context, db *mongo.Database) error`

- [ ] **Step 1: Write the failing tests for Config loading and Index declaration**

Create `backend-go/internal/config/config_test.go` to test that missing critical env variables fail validation and valid ones parse correctly. Create `backend-go/internal/database/mongo_test.go` defining expected index models for `messages`, `reviews`, `conversations`, `users`, and `comments`.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd backend-go; go test ./internal/config ./internal/database -v`  
Expected: FAIL (packages not found / undefined functions)

- [ ] **Step 3: Initialize Go module & Implement Config, Database & Index creation**

Run: `cd backend-go; go mod init reviewpedia-backend`  
Implement `internal/config/config.go` with `godotenv` support and validation for `JWT_SECRET`, `MONGODB_URI`, `PORT`.  
Implement `internal/database/mongo.go` initializing connection pooling and creating compound indexes:
- `messages`: `{ conversationId: 1, createdAt: 1 }`, `{ conversationId: 1, sender: 1, read: 1 }`
- `conversations`: `{ participants: 1 }`
- `reviews`: text index on `{ "product.name": "text", "product.brand": "text", "review.text": "text", "location.city": "text" }`, and `{ "location.h3Index": 1 }`, `{ "product.category": 1 }`
- `comments`: `{ reviewId: 1 }`, `{ parentId: 1 }`
- `users`: `{ username: 1 }` (unique), `{ email: 1 }` (unique)
- `emailotps`: TTL index on `createdAt` (600s)

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend-go; go test ./internal/config -v`  
Expected: PASS

- [ ] **Step 5: Commit scaffolding**

```bash
git add backend-go/go.mod backend-go/internal/config backend-go/internal/database
git commit -m "feat(backend-go): scaffold config and mongodb database layer with index registration"
```

---

### Task 2: Models, Authentication Domain & Middleware

**Files:**
- Create: `backend-go/internal/models/user.go`
- Create: `backend-go/internal/models/otp.go`
- Create: `backend-go/internal/services/auth_service.go`
- Create: `backend-go/internal/services/email_service.go`
- Create: `backend-go/internal/middleware/auth.go`
- Create: `backend-go/internal/handlers/auth_handler.go`
- Test: `backend-go/internal/services/auth_service_test.go`
- Test: `backend-go/internal/handlers/auth_handler_test.go`

**Interfaces:**
- Consumes: `database.Connect`, `config.Config`
- Produces: `middleware.RequireAuth(jwtSecret string) gin.HandlerFunc`
- Produces: `middleware.OptionalAuth(jwtSecret string) gin.HandlerFunc`
- Produces: `auth_handler.RegisterRoutes(r *gin.RouterGroup, svc *auth_service.AuthService)`

- [ ] **Step 1: Write failing unit tests for password hashing, JWT generation/validation, and OTP lifecycle**

In `backend-go/internal/services/auth_service_test.go`, test password bcrypt comparison, JWT claim extraction (userID, username, role), and OTP generation/expiration. In `auth_handler_test.go`, test `/api/auth/register`, `/api/auth/login`, and `/api/auth/me`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend-go; go test ./internal/services ./internal/handlers -v`  
Expected: FAIL (types/functions undefined)

- [ ] **Step 3: Implement Auth Domain & Middleware**

- `models/user.go`: `User` struct matching existing MongoDB document shape with BSON/JSON tags.
- `models/otp.go`: `EmailOtp` struct with `purpose`, `attempts`, and TTL fields.
- `services/email_service.go`: Resend HTTP API client sending HTML OTP emails. In dev/sandbox mode without keys, logs OTP safely without crashing.
- `services/auth_service.go`: Unified OTP verification helper (avoiding Node's 3x duplicate code), bcrypt hashing, JWT issuance with secure cookie/header options, cascade updates on profile/account deletion.
- `middleware/auth.go`: `RequireAuth` and `OptionalAuth` extracting token from `token` cookie or `Authorization: Bearer <token>` header.
- `handlers/auth_handler.go`: Endpoints: `/send-signup-otp`, `/register`, `/login`, `/logout`, `/me`, `/profile`, `/account`, `/send-forgot-password-otp`, `/reset-password`, `/user/:username`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend-go; go test ./internal/services ./internal/handlers -v`  
Expected: PASS

- [ ] **Step 5: Commit auth domain**

```bash
git add backend-go/internal/models backend-go/internal/services/auth_service* backend-go/internal/services/email_service* backend-go/internal/middleware backend-go/internal/handlers/auth_handler*
git commit -m "feat(backend-go): implement models, auth service, jwt middleware, and auth handlers"
```

---

### Task 3: Cloudinary Media Service, Uber H3 & Reviews Domain

**Files:**
- Create: `backend-go/internal/models/review.go`
- Create: `backend-go/internal/models/comment.go`
- Create: `backend-go/internal/services/media_service.go`
- Create: `backend-go/internal/services/review_service.go`
- Create: `backend-go/internal/handlers/review_handler.go`
- Create: `backend-go/internal/utils/h3.go`
- Test: `backend-go/internal/services/review_service_test.go`
- Test: `backend-go/internal/handlers/review_handler_test.go`

**Interfaces:**
- Consumes: `middleware.RequireAuth`, `middleware.OptionalAuth`, `models.User`
- Produces: `review_handler.RegisterRoutes(r *gin.RouterGroup, svc *review_service.ReviewService)`
- Produces: `h3.LatLngToCell(lat, lng float64, res int) string`

- [ ] **Step 1: Write failing tests for Review queries, H3 calculation, and Comment deletion**

In `review_service_test.go`, test:
1. `GetReviews` returns flat array matching category/search filters.
2. Single-query batch user profile pic and comment count aggregation.
3. Threaded comment recursive deletion in a single atomic bulk operation (avoiding Node's N+1 recursive queries).
4. `GetMyReviews` returns only reviews belonging to the authenticated user.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend-go; go test ./internal/services -run TestReview -v`  
Expected: FAIL

- [ ] **Step 3: Implement H3 indexing, Media Service, and Review Service/Handlers**

- `utils/h3.go`: Geospatial index computation (resolution 9) using Go H3 calculation.
- `services/media_service.go`: Direct upload to Cloudinary (`/image/upload`, `/video/upload`) and concurrent batch deletion (`uploader.destroy`) via goroutines. Enforces the 128 MB user quota.
- `services/review_service.go`:
  - `GetReviews`: Search by `$text` and category regex; batches author profile pics and comment counts in one aggregation pipeline.
  - `GetMyReviews`: Filter directly by user ID or username.
  - `CreateReview`: Parses multipart form, checks/updates user media quota, assigns H3 index, stores review.
  - `DeleteReview`: Parallel Cloudinary media cleanup, decrements user `totalMediaBytes`, deletes review.
  - `AddComment`, `ToggleLikeComment`, `DeleteComment`: Uses bulk `$in` parent IDs to delete nested replies in one query.
  - `ToggleLikeReview`, `UpdatePurchaseInfo`.
- `handlers/review_handler.go`: Mounts all `/api/reviews` endpoints.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend-go; go test ./internal/services ./internal/handlers -run Review -v`  
Expected: PASS

- [ ] **Step 5: Commit reviews domain**

```bash
git add backend-go/internal/models/review.go backend-go/internal/models/comment.go backend-go/internal/services/media_service.go backend-go/internal/services/review_service.go backend-go/internal/handlers/review_handler.go backend-go/internal/utils/h3.go
git commit -m "feat(backend-go): implement reviews, comments, h3 geo-indexing, and cloudinary media service"
```

---

### Task 4: Video Snippets Domain with Quota Leak Fix

**Files:**
- Create: `backend-go/internal/models/snippet.go`
- Create: `backend-go/internal/services/snippet_service.go`
- Create: `backend-go/internal/handlers/snippet_handler.go`
- Test: `backend-go/internal/services/snippet_service_test.go`
- Test: `backend-go/internal/handlers/snippet_handler_test.go`

**Interfaces:**
- Consumes: `services.MediaService`, `middleware.RequireAuth`
- Produces: `snippet_handler.RegisterRoutes(r *gin.RouterGroup, svc *snippet_service.SnippetService)`

- [ ] **Step 1: Write failing tests for Snippet CRUD and Quota Deletion Fix**

In `snippet_service_test.go`, test that:
1. Creating a snippet increases `user.totalMediaBytes`.
2. Deleting a snippet **decrements** `user.totalMediaBytes` and calls Cloudinary video deletion (fixing the Node quota leak bug).
3. `IncrementView` atomically increments views count.
4. Liking a snippet uses atomic `$addToSet`/`$pull` to avoid race conditions.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend-go; go test ./internal/services -run TestSnippet -v`  
Expected: FAIL

- [ ] **Step 3: Implement Snippet Service and Handlers**

- `models/snippet.go`: `Snippet` struct with embedded comments and product fields matching existing MongoDB schema.
- `services/snippet_service.go`: CRUD operations, atomic like toggling, view increment, and quota-aware deletion that cleans up Cloudinary video assets and decrements user storage.
- `handlers/snippet_handler.go`: Endpoints: `GET /api/snippets`, `GET /api/snippets/:id`, `POST /api/snippets`, `POST /api/snippets/:id/like`, `POST /api/snippets/:id/view`, `DELETE /api/snippets/:id`, and snippet comments endpoints.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend-go; go test ./internal/services ./internal/handlers -run Snippet -v`  
Expected: PASS

- [ ] **Step 5: Commit snippets domain**

```bash
git add backend-go/internal/models/snippet.go backend-go/internal/services/snippet_service.go backend-go/internal/handlers/snippet_handler.go
git commit -m "feat(backend-go): implement video snippets with atomic likes and quota-leak resolution"
```

---

### Task 5: Native WebSocket Hub & Real-Time Chat Domain

**Files:**
- Create: `backend-go/internal/models/conversation.go`
- Create: `backend-go/internal/models/message.go`
- Create: `backend-go/internal/websocket/hub.go`
- Create: `backend-go/internal/websocket/client.go`
- Create: `backend-go/internal/services/chat_service.go`
- Create: `backend-go/internal/handlers/chat_handler.go`
- Test: `backend-go/internal/websocket/hub_test.go`
- Test: `backend-go/internal/services/chat_service_test.go`

**Interfaces:**
- Consumes: `middleware.RequireAuth`, `services.MediaService`
- Produces: `websocket.NewHub() *Hub`
- Produces: `chat_handler.RegisterRoutes(r *gin.RouterGroup, svc *chat_service.ChatService, hub *websocket.Hub)`

- [ ] **Step 1: Write failing tests for WebSocket Hub routing and Chat message persistence**

Test that:
1. Hub authenticates connection via JWT handshake and registers client under `client.UserID`.
2. Sending a message delivers event `receive_message` specifically to the recipient's active connection.
3. Marking conversation as read emits `messages_read` to other participant.
4. Unread counts use compound indexed MongoDB query.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend-go; go test ./internal/websocket ./internal/services -run Chat -v`  
Expected: FAIL

- [ ] **Step 3: Implement WebSocket Hub, Client Pump, and Chat Service/Handlers**

- `websocket/hub.go`: Manages user connection pools with concurrency-safe maps (`sync.RWMutex`). Methods: `BroadcastToUser(userID string, event string, payload any)`.
- `websocket/client.go`: Goroutine read and write pumps with ping/pong keepalive (54s timeout).
- `services/chat_service.go`:
  - `GetConversations`: Populates participants and batch-calculates unread counts using indexed aggregation.
  - `CreateOrGetConversation`: Atomic upsert with sorted participant IDs.
  - `SendMessage`: Persists message, broadcasts `receive_message` via Hub.
  - `MarkAsRead`: Updates messages, broadcasts `messages_read` via Hub.
  - `DeleteConversation` and `DeleteMessage`: Bulk cleans Cloudinary media and adjusts quotas in single queries.
- `handlers/chat_handler.go`: WebSocket upgrade handler at `/ws`, plus REST routes `/api/chat/*`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend-go; go test ./internal/websocket ./internal/services -run Chat -v`  
Expected: PASS

- [ ] **Step 5: Commit chat and websocket domain**

```bash
git add backend-go/internal/models/conversation.go backend-go/internal/models/message.go backend-go/internal/websocket backend-go/internal/services/chat_service.go backend-go/internal/handlers/chat_handler.go
git commit -m "feat(backend-go): implement native websocket hub, client pumps, and chat domain"
```

---

### Task 6: Frontend WebSocket Drop-In Adapter & Profile Optimization

**Files:**
- Create: `frontend/src/utils/wsClient.js`
- Modify: `frontend/src/context/ChatContext.jsx`
- Modify: `frontend/src/components/ChatApp.jsx`
- Modify: `frontend/src/App.jsx:162-178`
- Test: manual integration & frontend build

**Interfaces:**
- Consumes: Backend `/ws` endpoint
- Produces: `wsClient` providing `.on(event, handler)`, `.off(event, handler)`, `.emit(event, data)`, `.close()`

- [ ] **Step 1: Create `frontend/src/utils/wsClient.js`**

Implement a lightweight, auto-reconnecting native WebSocket client that encapsulates connection management, JWT token query parameter passing (`/ws?token=...`), and event dispatching (`.on()`, `.off()`, `.emit()`) matching the `{ event, data }` JSON wire format.

- [ ] **Step 2: Replace `socket.io-client` in `ChatContext.jsx` and `ChatApp.jsx`**

Replace `import { io } from 'socket.io-client'` with `import { getSocket } from '../utils/wsClient'`. Keep all `socket.on('receive_message', ...)`, `socket.emit(...)`, and listener cleanups unchanged.

- [ ] **Step 3: Update `App.jsx` to use direct `/api/reviews/my` endpoint**

In `App.jsx:162-178` (`handleOpenMyReviews`), update the fetch call from downloading all `/api/reviews` to calling `${API_URL}/api/reviews/my` with auth headers.

- [ ] **Step 4: Verify frontend build compiles without errors**

Run: `cd frontend; npm run build`  
Expected: Build finishes with exit code 0.

- [ ] **Step 5: Commit frontend adapter**

```bash
git add frontend/src/utils/wsClient.js frontend/src/context/ChatContext.jsx frontend/src/components/ChatApp.jsx frontend/src/App.jsx
git commit -m "feat(frontend): replace socket.io with native websocket adapter and optimize my reviews fetch"
```

---

### Task 7: Metadata Scraper & Google Gemini AI B2B Sales Agents in Go

**Files:**
- Create: `backend-go/internal/utils/metadata_scraper.go`
- Create: `backend-go/internal/services/agent_service.go`
- Create: `backend-go/internal/handlers/agent_handler.go`
- Test: `backend-go/internal/utils/metadata_scraper_test.go`
- Test: `backend-go/internal/services/agent_service_test.go`

**Interfaces:**
- Consumes: `google.golang.org/genai`, `config.Config`
- Produces: `agent_handler.RegisterRoutes(r *gin.RouterGroup, svc *agent_service.AgentService)`
- Produces: `metadata_scraper.Fetch(urlStr string) (*Metadata, error)`

- [ ] **Step 1: Write failing tests for SSRF-safe Metadata Scraper and Agent handlers**

Test that:
1. `metadata_scraper.Fetch("http://127.0.0.1")` and private IPs are blocked with an SSRF error.
2. `metadata_scraper.Fetch` extracts Open Graph title, description, and image within a 1MB response limit.
3. `TriggerProspecting` and `TriggerHexagonSummary` execute without hardcoded email overrides.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd backend-go; go test ./internal/utils ./internal/services -run Agent -v`  
Expected: FAIL

- [ ] **Step 3: Implement Metadata Scraper and AI Agent Service/Handlers**

- `utils/metadata_scraper.go`: Uses `golang.org/x/net/html` with WhatsApp user-agent, SSRF validation blocking private/loopback IP ranges, and a 1 MB stream reader limit.
- `services/agent_service.go`: Integrates with `google.golang.org/genai` (Gemini 2.5 Flash).
  - Removes the hardcoded duplicate boAt email blast to `sourishmusib@gmail.com`.
  - Dispatches to `demoEmail` if supplied; if Resend rejects unverified domains (sandbox restriction), records outreach in MongoDB as `simulated` without crashing.
  - Implements `HexagonSummaryAgent`: generates geo-sentiment summaries from review batches.
- `handlers/agent_handler.go`: Mounts `/api/agents/prospecting`, `/api/agents/deal-intelligence`, `/api/agents/hexagon-summary`.

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd backend-go; go test ./internal/utils ./internal/services ./internal/handlers -run Agent -v`  
Expected: PASS

- [ ] **Step 5: Commit metadata scraper and AI agents**

```bash
git add backend-go/internal/utils/metadata_scraper* backend-go/internal/services/agent_service* backend-go/internal/handlers/agent_handler*
git commit -m "feat(backend-go): implement ssrf-safe metadata scraper and gemini ai sales agents"
```

---

### Task 8: Server Wiring, Dead Code Elimination & Full Verification

**Files:**
- Modify: `backend-go/cmd/server/main.go`
- Create: `backend-go/Dockerfile`
- Delete: `backend/scratch/` (7 unused test scripts)
- Delete: `tmp-test.js`
- Test: Full backend build and live smoke test

**Interfaces:**
- Produces: Production-ready Go HTTP server listening on `:3001` (or `$PORT`), serving all `/api/*` and `/ws` routes.

- [ ] **Step 1: Wire all routers and middleware in `cmd/server/main.go`**

Initialize Config, MongoDB connection, Index registration, WebSocket Hub, all Services, and Gin router with CORS, Recovery, and Logger. Support graceful shutdown on `SIGINT`/`SIGTERM`.

- [ ] **Step 2: Delete dead scratch files and hackathon remnants**

Remove:
- `backend/scratch/checkChannel.js`
- `backend/scratch/getBeebom.js`
- `backend/scratch/resolveAllReal.js`
- `backend/scratch/resolveChannels.js`
- `backend/scratch/test-resend.js`
- `backend/scratch/testGeminiKey.js`
- `backend/scratch/testTranscript.js`
- `tmp-test.js`

- [ ] **Step 3: Create multi-stage Dockerfile**

Create `backend-go/Dockerfile` with `golang:1.27-alpine` builder and `alpine:latest` runner (~25 MB final image).

- [ ] **Step 4: Execute full test suite and build Go binary**

Run: `cd backend-go; go test ./... -v; go build -o server.exe ./cmd/server`  
Expected: All tests pass; `server.exe` compiles cleanly.

- [ ] **Step 5: Commit server wiring and cleanups**

```bash
git add backend-go/cmd/server/main.go backend-go/Dockerfile
git rm -r backend/scratch tmp-test.js
git commit -m "feat(backend-go): complete server wiring, add dockerfile, and remove dead code"
```

---

## Plan Self-Review Checklist

1. **Spec Coverage:**
   - Single binary Go backend replacing all Node endpoints: Tasks 1–5, 7, 8.
   - Native WebSockets replacing Socket.io: Task 5 & Task 6.
   - Mandatory MongoDB indexes: Task 1.
   - Preserving flat `/api/reviews` for Map: Task 3.
   - Adding `/api/reviews/my` for profile: Task 3 & Task 6.
   - Fixing Snippet media quota leak: Task 4.
   - Removing hardcoded boAt dummy email blast: Task 7.
   - Purging dead code (`backend/scratch/`, `tmp-test.js`): Task 8.
2. **Review Focus Verification:**
   - Unindexed MongoDB queries covered in Task 1.
   - WebSocket handshake rejection covered in Task 5.
   - Snippet deletion storage quota leak covered in Task 4.
   - Map flat JSON array format covered in Task 3.
   - SSRF metadata scraping safety covered in Task 7.
3. **Type Consistency:** Structs in `internal/models` align across repositories, services, and handlers. JSON tags precisely match the existing React frontend expectations.
