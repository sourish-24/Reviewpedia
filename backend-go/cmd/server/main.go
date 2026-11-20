package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/database"
	"reviewpedia-backend/internal/handlers"
	"reviewpedia-backend/internal/services"
	"reviewpedia-backend/internal/websocket"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Configuration error: %v", err)
	}

	gin.SetMode(cfg.GinMode)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	log.Printf("Connecting to MongoDB at %s (database: %s)...", maskURI(cfg.MongoURI), cfg.DBName)
	db, err := database.Connect(ctx, cfg.MongoURI, cfg.DBName)
	if err != nil {
		log.Fatalf("MongoDB connection failed: %v", err)
	}
	log.Println("MongoDB connected successfully.")

	log.Println("Ensuring required MongoDB indexes...")
	if err := database.EnsureIndexes(ctx, db); err != nil {
		log.Fatalf("Failed to register MongoDB indexes: %v", err)
	}
	log.Println("MongoDB indexes verified successfully.")

	// Initialize Services
	emailSvc := services.NewResendEmailService(cfg.ResendAPIKey, cfg.ResendFromEmail)
	authSvc := services.NewAuthService(db, cfg, emailSvc)
	mediaSvc := services.NewMediaService(cfg.CloudinaryCloudName, cfg.CloudinaryAPIKey, cfg.CloudinaryAPISecret)
	authSvc.SetMediaService(mediaSvc)
	reviewSvc := services.NewReviewService(db, mediaSvc)
	snippetSvc := services.NewSnippetService(db, mediaSvc)
	agentSvc := services.NewAgentService(db, cfg, emailSvc)

	// Initialize WebSocket Hub & Chat Service
	hub := websocket.NewHub()
	go hub.Run()
	chatSvc := services.NewChatService(db, mediaSvc, hub)
	adminSvc := services.NewAdminService(db, authSvc, hub)

	router := gin.Default()

	// CORS Middleware
	router.Use(func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if origin != "" && isAllowedOrigin(origin, cfg.FrontendURL) {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With")
			c.Header("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, PATCH, DELETE")
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})

	// Health check endpoint
	healthHandler := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":   "ok",
			"database": "connected",
			"time":     time.Now().UTC().Format(time.RFC3339),
		})
	}
	router.GET("/health", healthHandler)
	router.GET("/api/health", healthHandler)

	// Mount API Route Groups
	handlers.RegisterAuthRoutes(router.Group("/api/auth"), authSvc)
	handlers.RegisterReviewRoutes(router.Group("/api/reviews"), reviewSvc, cfg.JWTSecret)
	handlers.RegisterSnippetRoutes(router.Group("/api/snippets"), snippetSvc, cfg.JWTSecret)
	handlers.RegisterChatRoutes(router, chatSvc, hub, cfg.JWTSecret)
	handlers.RegisterAgentRoutes(router.Group("/api/agents"), agentSvc, cfg.JWTSecret)
	handlers.RegisterAdminRoutes(router.Group("/api/admin"), adminSvc, cfg.JWTSecret, db)

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: router,
	}

	// Start server in background goroutine
	go func() {
		log.Printf("Reviewpedia Go Backend listening on port %s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Server listen error: %v", err)
		}
	}()

	// Graceful shutdown on SIGINT or SIGTERM
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("Server shutdown error: %v", err)
	}

	if client := db.Client(); client != nil {
		if err := client.Disconnect(shutdownCtx); err != nil {
			log.Printf("MongoDB disconnect error: %v", err)
		} else {
			log.Println("MongoDB disconnected gracefully.")
		}
	}

	log.Println("Server exiting.")
}

func maskURI(rawURI string) string {
	parsed, err := url.Parse(rawURI)
	if err != nil {
		if len(rawURI) > 12 {
			return rawURI[:5] + "..." + rawURI[len(rawURI)-4:]
		}
		return "***"
	}
	return parsed.Redacted()
}

// isAllowedOrigin checks whether an incoming request Origin is permitted under Reviewpedia CORS policy.
// Allowed origins include:
// - Localhost development (http://localhost:*, http://127.0.0.1:*)
// - reviewpedia.co.in and any subdomain (*.reviewpedia.co.in)
// - *.vercel.app deployment previews
// - Configured FrontendURL (if non-empty)
func isAllowedOrigin(origin, frontendURL string) bool {
	if origin == "" {
		return false
	}

	if frontendURL != "" {
		if origin == frontendURL || strings.TrimRight(origin, "/") == strings.TrimRight(frontendURL, "/") {
			return true
		}
	}

	u, err := url.Parse(origin)
	if err != nil {
		return false
	}

	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return false
	}

	if hostname == "localhost" || hostname == "127.0.0.1" {
		return true
	}

	if hostname == "reviewpedia.co.in" || strings.HasSuffix(hostname, ".reviewpedia.co.in") {
		return true
	}

	if hostname == "vercel.app" || strings.HasSuffix(hostname, ".vercel.app") {
		return true
	}

	return false
}
