package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"reviewpedia-backend/internal/middleware"
	"reviewpedia-backend/internal/services"
)

// AgentHandler handles HTTP endpoints for AI B2B sales agents.
type AgentHandler struct {
	svc *services.AgentService
}

// NewAgentHandler constructs a new AgentHandler instance.
func NewAgentHandler(svc *services.AgentService) *AgentHandler {
	return &AgentHandler{svc: svc}
}

// RegisterAgentRoutes mounts agent routes onto the provided Gin router group.
func RegisterAgentRoutes(r *gin.RouterGroup, svc *services.AgentService, jwtSecret string) {
	h := NewAgentHandler(svc)
	db := svc.DB()
	r.POST("/prospecting", middleware.RequireAuth(jwtSecret, db), h.TriggerProspecting)
	r.POST("/deal-intelligence", middleware.RequireAuth(jwtSecret, db), h.TriggerDealIntelligence)
	r.POST("/hexagon-summary", h.TriggerHexagonSummary)
}

// RegisterRoutes is an alias on AgentHandler for convenience.
func (h *AgentHandler) RegisterRoutes(r *gin.RouterGroup, jwtSecret string) {
	RegisterAgentRoutes(r, h.svc, jwtSecret)
}

// TriggerProspecting executes the Prospecting Agent for uncontacted brands.
func (h *AgentHandler) TriggerProspecting(c *gin.Context) {
	var body struct {
		DemoEmail string `json:"demoEmail"`
	}
	_ = c.ShouldBindJSON(&body)

	results, err := h.svc.RunProspectingAgent(c.Request.Context(), body.DemoEmail)
	if err != nil {
		if strings.Contains(err.Error(), "Missing GEMINI_API_KEY") {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": gin.H{
					"message": "Missing GEMINI_API_KEY in .env",
				},
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": err.Error(),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"result":  results,
	})
}

// TriggerDealIntelligence executes the Deal Intelligence Agent for existing B2B clients.
func (h *AgentHandler) TriggerDealIntelligence(c *gin.Context) {
	var body struct {
		DemoEmail string `json:"demoEmail"`
	}
	_ = c.ShouldBindJSON(&body)

	results, err := h.svc.RunDealIntelligenceAgent(c.Request.Context(), body.DemoEmail)
	if err != nil {
		if strings.Contains(err.Error(), "Missing GEMINI_API_KEY") {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": gin.H{
					"message": "Missing GEMINI_API_KEY in .env",
				},
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": err.Error(),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"result":  results,
	})
}

// TriggerHexagonSummary generates a hyperlocal sentiment summary for up to 50 reviews in a hex cell.
func (h *AgentHandler) TriggerHexagonSummary(c *gin.Context) {
	var body struct {
		Reviews []services.HexagonReviewItem `json:"reviews"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Reviews == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{
				"message": "Invalid reviews array",
			},
		})
		return
	}

	summary, err := h.svc.RunHexagonSummaryAgent(c.Request.Context(), body.Reviews)
	if err != nil {
		if strings.Contains(err.Error(), "Missing GEMINI_API_KEY") {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": gin.H{
					"message": "Missing GEMINI_API_KEY in .env",
				},
			})
			return
		}
		if strings.Contains(err.Error(), "Invalid reviews array") {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": gin.H{
					"message": "Invalid reviews array",
				},
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message": err.Error(),
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"result":  summary,
	})
}
