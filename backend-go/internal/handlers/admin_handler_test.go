package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/handlers"
	"reviewpedia-backend/internal/models"
	"reviewpedia-backend/internal/services"
	"reviewpedia-backend/internal/websocket"
)

type adminTestEnv struct {
	router     *gin.Engine
	authSvc    *services.AuthService
	reviewSvc  *services.ReviewService
	snippetSvc *services.SnippetService
	adminSvc   *services.AdminService
	adminUser  *models.User
	modUser    *models.User
	regular    *models.User
	jwtSecret  string
	cleanup    func()
}

func setupAdminTestEnv(t *testing.T) *adminTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	for _, path := range []string{"../../.env", "../../../backend-go/.env", "../../../backend/.env", ".env"} {
		if _, err := os.Stat(path); err == nil {
			_ = godotenv.Load(path)
			break
		}
	}
	mongoURI := os.Getenv("MONGODB_URI")
	if mongoURI == "" {
		t.Skip("skipping integration test: MONGODB_URI not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	testDBName := "reviewpedia_test_admin_" + bson.NewObjectID().Hex()[:8]
	db, err := database.Connect(ctx, mongoURI, testDBName)
	if err != nil {
		t.Skipf("skipping test due to DB connection failure: %v", err)
	}

	jwtSecret := "admin-test-secret-key-123456"
	cfg := &config.Config{JWTSecret: jwtSecret, GinMode: "test"}
	mediaSvc := services.NewMediaService("testcloud", "testkey", "testsecret")
	authSvc := services.NewAuthService(db, cfg, services.NewMockEmailService())
	authSvc.SetMediaService(mediaSvc)
	reviewSvc := services.NewReviewService(db, mediaSvc)
	snippetSvc := services.NewSnippetService(db, mediaSvc)
	hub := websocket.NewHub()
	adminSvc := services.NewAdminService(db, authSvc, hub)

	hashed, _ := services.HashPassword("password123")
	now := time.Now().UTC()

	adminUser := &models.User{
		ID: bson.NewObjectID(), Username: "test_admin", Email: "admin@test.com",
		Password: hashed, Role: models.RoleAdmin, CreatedAt: now, UpdatedAt: now,
	}
	modUser := &models.User{
		ID: bson.NewObjectID(), Username: "test_mod", Email: "mod@test.com",
		Password: hashed, Role: models.RoleModerator, CreatedAt: now, UpdatedAt: now,
	}
	regular := &models.User{
		ID: bson.NewObjectID(), Username: "test_regular", Email: "regular@test.com",
		Password: hashed, Role: models.RoleUser, CreatedAt: now, UpdatedAt: now,
	}

	usersColl := db.Collection("users")
	_, _ = usersColl.InsertMany(ctx, []interface{}{adminUser, modUser, regular})

	router := gin.New()
	handlers.RegisterAuthRoutes(router.Group("/api/auth"), authSvc)
	handlers.RegisterReviewRoutes(router.Group("/api/reviews"), reviewSvc, jwtSecret)
	handlers.RegisterSnippetRoutes(router.Group("/api/snippets"), snippetSvc, jwtSecret)
	handlers.RegisterAdminRoutes(router.Group("/api/admin"), adminSvc, jwtSecret, db)

	return &adminTestEnv{
		router:     router,
		authSvc:    authSvc,
		reviewSvc:  reviewSvc,
		snippetSvc: snippetSvc,
		adminSvc:   adminSvc,
		adminUser:  adminUser,
		modUser:    modUser,
		regular:    regular,
		jwtSecret:  jwtSecret,
		cleanup: func() {
			_ = db.Drop(context.Background())
			_ = db.Client().Disconnect(context.Background())
		},
	}
}

func doJSONReq(router *gin.Engine, method, path, token string, payload interface{}) *httptest.ResponseRecorder {
	var bodyReader *bytes.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, path, bodyReader)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestAdminAndModeratorWorkflow(t *testing.T) {
	env := setupAdminTestEnv(t)
	defer env.cleanup()

	adminTok, _ := services.GenerateToken(env.adminUser, env.jwtSecret)
	modTok, _ := services.GenerateToken(env.modUser, env.jwtSecret)
	regTok, _ := services.GenerateToken(env.regular, env.jwtSecret)

	// Seed a scraped review matching modUser's username to ensure scraped reviews do NOT count as users
	// and do NOT inherit modUser's role badge.
	ctx := context.Background()
	scrapedRev := models.Review{
		ID:            bson.NewObjectID(),
		Product:       models.ProductInfo{Name: "Scraped Phone", Category: "Mobiles"},
		ReviewContent: models.ReviewContent{Text: "Scraped review", Rating: 4},
		User:          models.ReviewUser{Name: env.modUser.Username},
		Source:        models.ReviewSource{Platform: "Flipkart", IsScraped: true},
		Location:      models.ReviewLocation{City: "Delhi", Lat: 28.6, Lng: 77.2, H3Index: "893da164ebfffff"},
	}
	_, _ = env.reviewSvc.ReviewsCollection().InsertOne(ctx, scrapedRev)

	// 1. Authorization barriers
	if w := doJSONReq(env.router, http.MethodGet, "/api/admin/users", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodGet, "/api/admin/users", regTok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for regular user, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodGet, "/api/admin/users", modTok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for moderator, got %d", w.Code)
	}

	// 2. Admin lists real users only (count must be 3, NOT including scraped review authors)
	wList := doJSONReq(env.router, http.MethodGet, "/api/admin/users", adminTok, nil)
	if wList.Code != http.StatusOK {
		t.Fatalf("expected 200 listing users, got %d: %s", wList.Code, wList.Body.String())
	}
	var listRes services.ListUsersResult
	if err := json.Unmarshal(wList.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode listRes failed: %v", err)
	}
	if listRes.Counts.Total != 3 || len(listRes.Users) != 3 {
		t.Fatalf("expected exactly 3 real users, got total=%d len=%d", listRes.Counts.Total, len(listRes.Users))
	}

	// 3. Scraped reviews must NOT show moderator/admin role badge in GET /api/reviews
	wRevs := doJSONReq(env.router, http.MethodGet, "/api/reviews", "", nil)
	if wRevs.Code != http.StatusOK {
		t.Fatalf("GET /api/reviews failed: %d", wRevs.Code)
	}
	var revs []models.Review
	_ = json.Unmarshal(wRevs.Body.Bytes(), &revs)
	if len(revs) != 1 || revs[0].User.Role != "" {
		t.Fatalf("expected scraped review role to stay empty, got %+v", revs)
	}

	// 4. Regular user creates a review -> Moderator can delete it
	createdRev, err := env.reviewSvc.CreateReview(ctx, services.CreateReviewInput{
		Product:       models.ProductInfo{Name: "Test Laptop", Category: "Laptops"},
		ReviewContent: models.ReviewContent{Text: "Nice laptop", Rating: 5},
		Location:      models.ReviewLocation{City: "Mumbai", Lat: 19.07, Lng: 72.87},
	}, nil, env.regular.ID.Hex(), env.regular.Username)
	if err != nil {
		t.Fatalf("CreateReview failed: %v", err)
	}
	if createdRev.User.Role != models.RoleUser {
		t.Fatalf("expected review author role user, got %q", createdRev.User.Role)
	}

	wModDel := doJSONReq(env.router, http.MethodDelete, "/api/reviews/"+createdRev.ID.Hex(), modTok, nil)
	if wModDel.Code != http.StatusOK {
		t.Fatalf("expected moderator to delete user review, got %d: %s", wModDel.Code, wModDel.Body.String())
	}

	// 5. Promote regular user -> moderator and demote back -> immediate live enforcement
	if w := doJSONReq(env.router, http.MethodPatch, "/api/admin/users/"+env.regular.ID.Hex()+"/role", adminTok, map[string]string{"role": "admin"}); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when promoting to admin via API, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodPatch, "/api/admin/users/"+env.adminUser.ID.Hex()+"/role", adminTok, map[string]string{"role": "user"}); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 self-role change guard, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodPatch, "/api/admin/users/"+env.regular.ID.Hex()+"/role", adminTok, map[string]string{"role": "moderator"}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 promoting to moderator, got %d: %s", w.Code, w.Body.String())
	}

	// Verify previously signed regTok can now delete scraped review because DB role is live!
	wRegModDel := doJSONReq(env.router, http.MethodDelete, "/api/reviews/"+scrapedRev.ID.Hex(), regTok, nil)
	if wRegModDel.Code != http.StatusOK {
		t.Fatalf("expected promoted moderator with existing JWT to delete review, got %d: %s", wRegModDel.Code, wRegModDel.Body.String())
	}

	// 6. Ban & Unban enforcement (blocks existing JWT + login)
	if w := doJSONReq(env.router, http.MethodPatch, "/api/admin/users/"+env.regular.ID.Hex()+"/ban", adminTok, map[string]interface{}{"banned": true, "reason": "Spam"}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 banning user, got %d: %s", w.Code, w.Body.String())
	}
	if w := doJSONReq(env.router, http.MethodGet, "/api/reviews/my", regTok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected banned user JWT to be rejected with 403, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodPost, "/api/auth/login", "", map[string]string{"email": env.regular.Email, "password": "password123"}); w.Code != http.StatusForbidden {
		t.Fatalf("expected banned user login rejected with 403, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodPatch, "/api/admin/users/"+env.regular.ID.Hex()+"/ban", adminTok, map[string]interface{}{"banned": false}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 unbanning user, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodPost, "/api/auth/login", "", map[string]string{"email": env.regular.Email, "password": "password123"}); w.Code != http.StatusOK {
		t.Fatalf("expected unbanned user login 200, got %d: %s", w.Code, w.Body.String())
	}

	// 7. Delete user permanently + cascading removal
	_, _ = env.reviewSvc.CreateReview(ctx, services.CreateReviewInput{
		Product:       models.ProductInfo{Name: "Will Be Deleted", Category: "Mobiles"},
		ReviewContent: models.ReviewContent{Text: "Test review", Rating: 4},
		Location:      models.ReviewLocation{City: "Pune", Lat: 18.5, Lng: 73.8},
	}, nil, env.regular.ID.Hex(), env.regular.Username)

	if w := doJSONReq(env.router, http.MethodDelete, "/api/admin/users/"+env.adminUser.ID.Hex(), adminTok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 self-delete guard, got %d", w.Code)
	}
	if w := doJSONReq(env.router, http.MethodDelete, "/api/admin/users/"+env.regular.ID.Hex(), adminTok, nil); w.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting user, got %d: %s", w.Code, w.Body.String())
	}
	if w := doJSONReq(env.router, http.MethodGet, "/api/reviews/my", regTok, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected deleted user JWT rejected with 401, got %d", w.Code)
	}
}
