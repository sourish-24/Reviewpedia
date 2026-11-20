package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"reviewpedia-backend/internal/config"
	"reviewpedia-backend/internal/models"
)

var whitespaceCleaner = regexp.MustCompile(`\s+`)

// HexagonReviewItem represents an individual review object provided to the Hexagon Summary Agent.
type HexagonReviewItem struct {
	Rating float64 `json:"rating"`
	Text   string  `json:"text"`
}

// ProspectingResult holds the evaluated agent briefing result for a brand or client.
type ProspectingResult struct {
	Brand         string `json:"brand,omitempty"`
	Client        string `json:"client,omitempty"`
	Trigger       string `json:"trigger,omitempty"`
	Status        string `json:"status"`
	FinalResponse string `json:"finalResponse"`
}

// AgentService orchestrates Google Gemini AI B2B intelligence agents:
// Prospecting, Deal Intelligence, and Hexagon Summary.
type AgentService struct {
	db         *mongo.Database
	cfg        *config.Config
	emailSvc   EmailService
	geminiURL  string
	httpClient *http.Client
}

// NewAgentService constructs a new AgentService instance with production Gemini endpoint.
func NewAgentService(db *mongo.Database, cfg *config.Config, emailSvc EmailService) *AgentService {
	return NewAgentServiceWithURL(db, cfg, emailSvc, "https://generativelanguage.googleapis.com/v1beta")
}

// NewAgentServiceWithURL allows configuring a custom Gemini API endpoint for unit and mock tests.
func NewAgentServiceWithURL(db *mongo.Database, cfg *config.Config, emailSvc EmailService, geminiURL string) *AgentService {
	if geminiURL == "" {
		geminiURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	return &AgentService{
		db:         db,
		cfg:        cfg,
		emailSvc:   emailSvc,
		geminiURL:  geminiURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// DB returns the MongoDB database instance used by the AgentService.
func (s *AgentService) DB() *mongo.Database {
	return s.db
}

// Gemini REST API internal structs
type geminiPart struct {
	Text string `json:"text,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerateRequest struct {
	Contents []geminiContent `json:"contents"`
}

type geminiCandidate struct {
	Content struct {
		Role  string       `json:"role"`
		Parts []geminiPart `json:"parts"`
	} `json:"content"`
	FinishReason string `json:"finishReason"`
}

type geminiGenerateResponse struct {
	Candidates []geminiCandidate `json:"candidates"`
	Error      *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error,omitempty"`
}

// callGemini calls the Gemini 2.5 Flash model generateContent endpoint.
func (s *AgentService) callGemini(ctx context.Context, prompt string) (string, error) {
	if s.cfg.GeminiAPIKey == "" {
		return "", errors.New("Missing GEMINI_API_KEY in .env")
	}

	endpoint := fmt.Sprintf("%s/models/gemini-2.5-flash:generateContent?key=%s", s.geminiURL, s.cfg.GeminiAPIKey)

	reqPayload := geminiGenerateRequest{
		Contents: []geminiContent{
			{
				Role: "user",
				Parts: []geminiPart{
					{Text: prompt},
				},
			},
		},
	}

	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return "", fmt.Errorf("failed to marshal Gemini request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("failed to create Gemini HTTP request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", s.cfg.GeminiAPIKey)

	httpResp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("Gemini API call failed: %w", err)
	}
	defer httpResp.Body.Close()

	var genResp geminiGenerateResponse
	if err := json.NewDecoder(httpResp.Body).Decode(&genResp); err != nil {
		return "", fmt.Errorf("failed to decode Gemini API response: %w", err)
	}

	if genResp.Error != nil {
		return "", fmt.Errorf("Gemini API error (status %s): %s", genResp.Error.Status, genResp.Error.Message)
	}

	if len(genResp.Candidates) == 0 || len(genResp.Candidates[0].Content.Parts) == 0 {
		return "", errors.New("Gemini returned empty response candidate")
	}

	return strings.TrimSpace(genResp.Candidates[0].Content.Parts[0].Text), nil
}

// RunHexagonSummaryAgent accepts up to 50 review objects and prompts Gemini 2.5 Flash
// to generate a concise 2-3 paragraph hyperlocal sentiment summary.
func (s *AgentService) RunHexagonSummaryAgent(ctx context.Context, reviews []HexagonReviewItem) (string, error) {
	if s.cfg.GeminiAPIKey == "" {
		return "", errors.New("Missing GEMINI_API_KEY in .env")
	}

	if len(reviews) == 0 {
		return "", errors.New("Invalid reviews array")
	}

	// Truncate to prevent token exhaustion (max 50 reviews)
	sampleReviews := reviews
	if len(sampleReviews) > 50 {
		sampleReviews = sampleReviews[:50]
	}

	var sb strings.Builder
	for _, r := range sampleReviews {
		text := strings.TrimSpace(r.Text)
		if text == "" {
			continue
		}
		sb.WriteString(fmt.Sprintf("[Rating: %.1f/5] %s\n", r.Rating, text))
	}

	reviewsText := sb.String()
	if strings.TrimSpace(reviewsText) == "" {
		reviewsText = "No written review text available for this cluster."
	}

	prompt := fmt.Sprintf(`You are an expert geospatial market researcher analyzing a specific geographic cluster of consumer reviews.
Your goal is to provide a concise, high-impact summary of the consumer sentiment in this area.

Raw Review Data:
%s

Instructions:
1. Read through the reviews and identify the primary praises and the primary complaints.
2. Provide a 2-3 paragraph summary that captures the overall sentiment and key takeaways.
3. Do not mention individual review ratings, just summarize the themes.
4. Keep the tone professional, objective, and analytical.`, reviewsText)

	return s.callGemini(ctx, prompt)
}

// RunProspectingAgent scans MongoDB reviews for qualified brands, prompts Gemini 2.5 Flash
// to generate a personalized B2B outreach briefing, dispatches the email to demoEmail
// (or brand sales contact), and gracefully logs status in outreach_logs without crashing.
// NOTE: The legacy hardcoded dummy email blast to sourishmusib@gmail.com has been completely removed.
func (s *AgentService) RunProspectingAgent(ctx context.Context, demoEmail string) ([]ProspectingResult, error) {
	if s.cfg.GeminiAPIKey == "" {
		return nil, errors.New("Missing GEMINI_API_KEY in .env")
	}

	if s.db == nil {
		return nil, errors.New("database connection not initialized")
	}

	revCol := s.db.Collection("reviews")
	clientCol := s.db.Collection("b2b_clients")
	outreachCol := s.db.Collection("outreach_logs")

	// Aggregation pipeline to group reviews by brand
	pipeline := mongo.Pipeline{
		bson.D{{Key: "$project", Value: bson.D{
			{Key: "brand", Value: bson.D{{Key: "$ifNull", Value: bson.A{
				"$product.brand",
				bson.D{{Key: "$arrayElemAt", Value: bson.A{
					bson.D{{Key: "$split", Value: bson.A{"$product.name", " "}}},
					0,
				}}},
			}}}},
			{Key: "reviewer", Value: "$user.name"},
		}}},
		bson.D{{Key: "$match", Value: bson.D{
			{Key: "brand", Value: bson.D{{Key: "$nin", Value: bson.A{"", nil}}}},
		}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$brand"},
			{Key: "totalReviews", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: "uniqueReviewers", Value: bson.D{{Key: "$addToSet", Value: "$reviewer"}}},
		}}},
		bson.D{{Key: "$project", Value: bson.D{
			{Key: "brandName", Value: "$_id"},
			{Key: "totalReviews", Value: 1},
			{Key: "reviewerCount", Value: bson.D{{Key: "$size", Value: "$uniqueReviewers"}}},
		}}},
	}

	cursor, err := revCol.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate brand reviews: %w", err)
	}
	defer cursor.Close(ctx)

	type aggregatedBrand struct {
		BrandName     string `bson:"brandName"`
		TotalReviews  int    `bson:"totalReviews"`
		ReviewerCount int    `bson:"reviewerCount"`
	}

	var allBrands []aggregatedBrand
	if err := cursor.All(ctx, &allBrands); err != nil {
		return nil, fmt.Errorf("failed to decode aggregated brands: %w", err)
	}

	// Filter qualified brands (totalReviews >= 10 && reviewerCount >= 1; fallback to >= 1 for test/demo)
	var qualifiedBrands []aggregatedBrand
	for _, b := range allBrands {
		if b.TotalReviews >= 10 && b.ReviewerCount >= 1 {
			qualifiedBrands = append(qualifiedBrands, b)
		}
	}
	if len(qualifiedBrands) == 0 && len(allBrands) > 0 {
		// Fallback for smaller/demo databases so pipeline triggers consistently
		for _, b := range allBrands {
			if b.TotalReviews >= 1 {
				qualifiedBrands = append(qualifiedBrands, b)
			}
		}
	}

	results := make([]ProspectingResult, 0)

	for _, b := range qualifiedBrands {
		brandName := b.BrandName

		// Skip if already an existing B2B client
		var existingClient models.B2BClient
		err := clientCol.FindOne(ctx, bson.M{
			"companyName": bson.M{"$regex": brandName, "$options": "i"},
		}).Decode(&existingClient)
		if err == nil && existingClient.CompanyName != "" {
			continue
		}

		// Gather brand context from reviews
		brandFilter := bson.M{
			"$or": []bson.M{
				{"product.brand": bson.M{"$regex": brandName, "$options": "i"}},
				{"product.name": bson.M{"$regex": brandName, "$options": "i"}},
			},
		}

		brandCursor, err := revCol.Find(ctx, brandFilter)
		if err != nil {
			continue
		}

		var brandReviews []models.Review
		_ = brandCursor.All(ctx, &brandReviews)
		brandCursor.Close(ctx)

		if len(brandReviews) == 0 {
			continue
		}

		totalReviews := len(brandReviews)
		var ratingSum float64
		cityCounts := make(map[string]int)
		hexCounts := make(map[string]int)
		var totalDemand float64

		for _, r := range brandReviews {
			ratingSum += r.ReviewContent.Rating
			if r.Location.City != "" {
				cityCounts[r.Location.City]++
			}
			if r.Location.H3Index != "" {
				hexCounts[r.Location.H3Index]++
			}
			totalDemand += r.Analytics.DemandSignals
		}

		avgRating := ratingSum / float64(totalReviews)

		topCity := "Metro Area"
		topCityCount := 0
		for city, count := range cityCounts {
			if count > topCityCount {
				topCity = city
				topCityCount = count
			}
		}

		topHex := "Cluster"
		topHexCount := 0
		for hex, count := range hexCounts {
			if count > topHexCount {
				topHex = hex
				topHexCount = count
			}
		}

		// Determine destination email: strictly demoEmail or brand contact, NEVER sourishmusib
		targetEmail := strings.TrimSpace(demoEmail)
		if targetEmail == "" {
			cleanBrand := strings.ToLower(whitespaceCleaner.ReplaceAllString(brandName, ""))
			targetEmail = fmt.Sprintf("sales@%s.com", cleanBrand)
		}

		prompt := fmt.Sprintf(`You are the Prospecting Agent for Reviewpedia, a hyperlocal product review platform.
Your job is to research a brand, understand their presence on Reviewpedia,
and compose a personalized B2B outreach email under 150 words that demonstrates the value of
Reviewpedia's B2B intelligence product.

Brand Statistics:
- Brand Name: %s
- Total Verified Reviews: %d
- Average Rating: %.2f / 5.0
- Dominant Geographic City: %s (%d reviews)
- Top Hyperlocal Hexagon Cluster: %s (%d reviews)
- Total Demand Signal Clicks: %.0f

Instructions:
1. Compose a highly personalized B2B intelligence briefing under 150 words using ONLY the statistics provided above.
2. The briefing MUST include: specific total review count, dominant city, sentiment takeaways, and a clear call to action to access Reviewpedia's raw vendor data.
3. Keep the email under 150 words. Be specific, not generic.
4. Sign off exactly as: The Reviewpedia Intelligence Team`, brandName, totalReviews, avgRating, topCity, topCityCount, topHex, topHexCount, totalDemand)

		briefingText, err := s.callGemini(ctx, prompt)
		if err != nil {
			log.Printf("[ProspectingAgent] Gemini execution error for %s: %v", brandName, err)
			results = append(results, ProspectingResult{
				Brand:         brandName,
				Status:        "Failed",
				FinalResponse: fmt.Sprintf("LLM API Error: %s", err.Error()),
			})
			continue
		}

		subject := fmt.Sprintf("Reviewpedia Intelligence: Surge in %s Consumer Reviews (%s)", brandName, topCity)
		htmlBody := fmt.Sprintf(`
			<div style="font-family: sans-serif; color: #333; line-height: 1.6; max-width: 600px; padding: 20px;">
				<div style="padding: 12px 20px; background: #0284c7; color: white; border-radius: 8px; font-weight: bold; margin-bottom: 16px;">
					Reviewpedia B2B Market Intelligence
				</div>
				<p>%s</p>
			</div>`, strings.ReplaceAll(briefingText, "\n", "<br/>"))

		// Dispatch email and record in outreach_logs
		status := "simulated"
		if s.emailSvc != nil {
			sendErr := s.emailSvc.SendOutreachEmail(targetEmail, subject, htmlBody)
			if sendErr != nil {
				log.Printf("[ProspectingAgent] Resend sandbox restriction or email dispatch error for %s (%s): %v. Gracefully recording as simulated.", brandName, targetEmail, sendErr)
				status = "simulated"
			} else if s.cfg.ResendAPIKey != "" {
				status = "sent"
			}
		}

		logEntry := models.OutreachLog{
			ID:        bson.NewObjectID(),
			BrandName: brandName,
			Email:     targetEmail,
			Subject:   subject,
			Body:      briefingText,
			Status:    status,
			Date:      time.Now().UTC(),
		}
		_, _ = outreachCol.InsertOne(ctx, logEntry)

		results = append(results, ProspectingResult{
			Brand:         brandName,
			Status:        "Evaluated",
			FinalResponse: briefingText,
		})
	}

	return results, nil
}

// RunDealIntelligenceAgent analyzes existing B2B clients for review velocity spikes
// and sentiment shifts, generating re-engagement briefs and recording status in outreach_logs.
func (s *AgentService) RunDealIntelligenceAgent(ctx context.Context, demoEmail string) ([]ProspectingResult, error) {
	if s.cfg.GeminiAPIKey == "" {
		return nil, errors.New("Missing GEMINI_API_KEY in .env")
	}

	if s.db == nil {
		return nil, errors.New("database connection not initialized")
	}

	clientCol := s.db.Collection("b2b_clients")
	revCol := s.db.Collection("reviews")
	outreachCol := s.db.Collection("outreach_logs")

	cursor, err := clientCol.Find(ctx, bson.M{})
	if err != nil {
		return nil, fmt.Errorf("failed to query b2b clients: %w", err)
	}
	defer cursor.Close(ctx)

	var clients []models.B2BClient
	if err := cursor.All(ctx, &clients); err != nil {
		return nil, fmt.Errorf("failed to decode b2b clients: %w", err)
	}

	results := make([]ProspectingResult, 0)

	for _, client := range clients {
		trigger := ""

		daysSinceLogin := time.Since(client.LastLogin).Hours() / 24.0
		if daysSinceLogin >= 7 {
			trigger = "Inactive 7+ days"
		}

		// Check for urgent negative sentiment spikes (sentimentScore < 0.5)
		negativeFilter := bson.M{
			"$or": []bson.M{
				{"product.brand": bson.M{"$regex": client.CompanyName, "$options": "i"}},
				{"product.name": bson.M{"$regex": client.CompanyName, "$options": "i"}},
			},
			"analytics.sentimentScore": bson.M{"$lt": 0.5},
		}

		negativeCount, _ := revCol.CountDocuments(ctx, negativeFilter)
		if negativeCount >= 5 {
			trigger = "Urgent Negative Spike"
		}

		if trigger == "" {
			trigger = "Demo Trigger Active"
		}

		// Count new reviews since last login
		newReviewsFilter := bson.M{
			"$or": []bson.M{
				{"product.brand": bson.M{"$regex": client.CompanyName, "$options": "i"}},
				{"product.name": bson.M{"$regex": client.CompanyName, "$options": "i"}},
			},
			"createdAt": bson.M{"$gt": client.LastLogin},
		}

		newReviewsCount, _ := revCol.CountDocuments(ctx, newReviewsFilter)

		targetEmail := strings.TrimSpace(demoEmail)
		if targetEmail == "" {
			targetEmail = client.ContactEmail
		}
		if targetEmail == "" {
			targetEmail = "partner@reviewpedia.org"
		}

		prompt := fmt.Sprintf(`You are the Deal Intelligence Agent for Reviewpedia.
A B2B client has not logged in recently or has a severe sentiment spike. Your job is to find the most
interesting and actionable insight about their products on the platform since their last login,
and send them a concise intelligence briefing under 150 words that makes them want to log back in immediately.

Client Profile:
- Company Name: %s
- Trigger Cause: %s
- Days Inactive: %.1f days
- New Reviews Since Last Login: %d
- Negative Sentiment Spikes Detected: %d

Briefing structure:
- Opening line: exactly what happened since they last logged in (numbers only).
- Highlight 1: the most important negative signal (if any) with city context.
- Highlight 2: the most positive demand signal.
- Closing: a single link to log into their dashboard to see full details.

Rules:
- Never invent data. Only use facts provided above.
- If there is a sentiment spike, lead with that — it is urgent.
- Do not use marketing fluff. Be direct and data-first.
- Keep the briefing under 150 words.`, client.CompanyName, trigger, daysSinceLogin, newReviewsCount, negativeCount)

		briefingText, err := s.callGemini(ctx, prompt)
		if err != nil {
			log.Printf("[DealIntelligenceAgent] Gemini execution error for %s: %v", client.CompanyName, err)
			results = append(results, ProspectingResult{
				Client:        client.CompanyName,
				Trigger:       trigger,
				Status:        "Failed",
				FinalResponse: fmt.Sprintf("LLM API Error: %s", err.Error()),
			})
			continue
		}

		subject := fmt.Sprintf("Reviewpedia Intelligence Briefing: %s Update [%s]", client.CompanyName, trigger)
		htmlBody := fmt.Sprintf(`
			<div style="font-family: sans-serif; color: #333; line-height: 1.6; max-width: 600px; padding: 20px;">
				<div style="padding: 12px 20px; background: #0284c7; color: white; border-radius: 8px; font-weight: bold; margin-bottom: 16px;">
					Reviewpedia Deal Intelligence Briefing
				</div>
				<p>%s</p>
			</div>`, strings.ReplaceAll(briefingText, "\n", "<br/>"))

		// Update client lastReportSent timestamp
		now := time.Now().UTC()
		_, _ = clientCol.UpdateOne(ctx, bson.M{"client_id": client.ClientID}, bson.M{"$set": bson.M{"lastReportSent": now}})

		// Dispatch email and record in outreach_logs
		status := "simulated"
		if s.emailSvc != nil {
			sendErr := s.emailSvc.SendOutreachEmail(targetEmail, subject, htmlBody)
			if sendErr != nil {
				log.Printf("[DealIntelligenceAgent] Resend sandbox restriction or email dispatch error for %s (%s): %v. Recording as simulated.", client.CompanyName, targetEmail, sendErr)
				status = "simulated"
			} else if s.cfg.ResendAPIKey != "" {
				status = "report_sent"
			}
		}

		logEntry := models.OutreachLog{
			ID:        bson.NewObjectID(),
			BrandName: client.ClientID,
			Email:     targetEmail,
			Subject:   subject,
			Body:      briefingText,
			Status:    status,
			Date:      now,
		}
		_, _ = outreachCol.InsertOne(ctx, logEntry)

		results = append(results, ProspectingResult{
			Client:        client.CompanyName,
			Trigger:       trigger,
			Status:        "Evaluated",
			FinalResponse: briefingText,
		})
	}

	return results, nil
}
