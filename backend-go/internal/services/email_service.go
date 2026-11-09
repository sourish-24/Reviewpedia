package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"reviewpedia-backend/internal/models"
)

// EmailService defines the interface for dispatching transactional emails.
type EmailService interface {
	SendOtpEmail(to, otp, purpose, username string) error
	SendOutreachEmail(to, subject, htmlBody string) error
}

// ResendEmailService dispatches emails via the Resend HTTP REST API.
type ResendEmailService struct {
	apiKey     string
	fromEmail  string
	apiURL     string
	httpClient *http.Client
}

// NewResendEmailService constructs a ResendEmailService.
func NewResendEmailService(apiKey, fromEmail string) *ResendEmailService {
	if fromEmail == "" {
		fromEmail = "Reviewpedia <onboarding@resend.dev>"
	}
	return &ResendEmailService{
		apiKey:     apiKey,
		fromEmail:  fromEmail,
		apiURL:     "https://api.resend.com/emails",
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

// NewResendEmailServiceWithURL constructs a ResendEmailService with a custom endpoint URL (useful for testing).
func NewResendEmailServiceWithURL(apiKey, fromEmail, apiURL string) *ResendEmailService {
	svc := NewResendEmailService(apiKey, fromEmail)
	if apiURL != "" {
		svc.apiURL = apiURL
	}
	return svc
}

// SendOtpEmail sends a 6-digit OTP email with an HTML template.
func (s *ResendEmailService) SendOtpEmail(to, otp, purpose, username string) error {
	var subject, titleText, actionDesc string

	switch purpose {
	case models.OtpPurposeEmailUpdate:
		subject = fmt.Sprintf("%s is your Reviewpedia email change code", otp)
		titleText = "Confirm Email Change"
		actionDesc = "You requested to update your Reviewpedia account email address. Please use the following 6-digit verification code to confirm this change:"
	case models.OtpPurposeForgotPassword:
		subject = fmt.Sprintf("%s is your Reviewpedia password reset code", otp)
		titleText = "Reset Your Password"
		actionDesc = "You requested to reset your Reviewpedia account password. Please use the following 6-digit verification code to set your new password:"
	default:
		subject = fmt.Sprintf("%s is your Reviewpedia verification code", otp)
		titleText = "Verify Your Email"
		actionDesc = "Thank you for joining Reviewpedia! Please use the following 6-digit verification code to complete your registration:"
	}

	greeting := ""
	if username != "" {
		greeting = fmt.Sprintf("Hi <strong>%s</strong>,<br>", username)
	}

	year := time.Now().Year()

	htmlContent := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>%s</title>
</head>
<body style="margin: 0; padding: 0; background-color: #0f172a; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; color: #f8fafc;">
    <table width="100%%" border="0" cellspacing="0" cellpadding="0" style="background-color: #0f172a; padding: 40px 20px;">
        <tr>
            <td align="center">
                <table width="100%%" border="0" cellspacing="0" cellpadding="0" style="max-width: 500px; background-color: #1e293b; border-radius: 16px; border: 1px solid rgba(255, 255, 255, 0.1); overflow: hidden; box-shadow: 0 10px 25px rgba(0, 0, 0, 0.5);">
                    <tr>
                        <td style="padding: 32px 32px 20px 32px; text-align: center;">
                            <div style="display: inline-block; padding: 10px 18px; background: linear-gradient(135deg, #0ea5e9, #0284c7); border-radius: 12px; margin-bottom: 16px;">
                                <span style="font-size: 1.25rem; font-weight: 700; color: #ffffff; letter-spacing: -0.02em;">Reviewpedia</span>
                            </div>
                            <h1 style="margin: 0; font-size: 1.5rem; font-weight: 700; color: #ffffff;">%s</h1>
                        </td>
                    </tr>
                    <tr>
                        <td style="padding: 0 32px 24px 32px; text-align: center;">
                            <p style="margin: 0 0 24px 0; font-size: 0.95rem; color: #94a3b8; line-height: 1.6;">
                                %s%s
                            </p>
                            <div style="background-color: #0f172a; border: 1px solid #0ea5e9; border-radius: 12px; padding: 18px; margin: 0 auto 24px auto; max-width: 280px; text-align: center;">
                                <span style="font-family: 'Courier New', Courier, monospace; font-size: 2.2rem; font-weight: 800; letter-spacing: 8px; color: #38bdf8;">%s</span>
                            </div>
                            <p style="margin: 0; font-size: 0.82rem; color: #64748b;">
                                This code is valid for <strong>10 minutes</strong>. If you did not make this request, you can safely ignore this email.
                            </p>
                        </td>
                    </tr>
                    <tr>
                        <td style="padding: 20px 32px; background-color: #0f172a; border-top: 1px solid rgba(255, 255, 255, 0.05); text-align: center;">
                            <p style="margin: 0; font-size: 0.75rem; color: #64748b;">
                                © %d Reviewpedia. All rights reserved.
                            </p>
                        </td>
                    </tr>
                </table>
            </td>
        </tr>
    </table>
</body>
</html>`, subject, titleText, greeting, actionDesc, otp, year)

	// Always log OTP to server console for development & debugging
	log.Printf("\n======================================================\n🔑 [REVIEWPEDIA OTP] Purpose: %s\n📧 To: %s\n🔢 Code: %s\n======================================================\n", strings.ToUpper(purpose), to, otp)

	if s.apiKey == "" {
		log.Println("⚠️ RESEND_API_KEY is not configured. OTP was only logged to server console.")
		return nil
	}

	payload := map[string]interface{}{
		"from":    s.fromEmail,
		"to":      []string{to},
		"subject": subject,
		"html":    htmlContent,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal email payload: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, s.apiURL, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+s.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		log.Printf("⚠️ Failed to send OTP email via Resend: %v", err)
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		log.Printf("⚠️ Resend API returned error status %d: %v", resp.StatusCode, errResp)
		// Non-fatal in dev/testing mode
		return nil
	}

	return nil
}

// SendOutreachEmail sends an intelligence outreach briefing email via Resend.
func (s *ResendEmailService) SendOutreachEmail(to, subject, htmlBody string) error {
	log.Printf("\n======================================================\n📧 [REVIEWPEDIA OUTREACH] To: %s\n📋 Subject: %s\n======================================================\n", to, subject)

	if s.apiKey == "" {
		log.Println("⚠️ RESEND_API_KEY is not configured. Outreach email was logged to server console.")
		return nil
	}

	payload := map[string]interface{}{
		"from":    s.fromEmail,
		"to":      []string{to},
		"subject": subject,
		"html":    htmlBody,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal email payload: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, s.apiURL, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+s.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("resend request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		return fmt.Errorf("resend api error status %d: %v", resp.StatusCode, errResp)
	}

	return nil
}

// MockSentEmail records sent OTPs for tests.
type MockSentEmail struct {
	To       string
	OTP      string
	Purpose  string
	Username string
}

// MockOutreachEmail records sent outreach briefings for tests.
type MockOutreachEmail struct {
	To       string
	Subject  string
	HTMLBody string
}

// MockEmailService records dispatched emails in memory for unit and integration testing.
type MockEmailService struct {
	SentEmails     []MockSentEmail
	OutreachEmails []MockOutreachEmail
	SendError      error // Optional injected error to test failure/sandbox simulation
}

func NewMockEmailService() *MockEmailService {
	return &MockEmailService{
		SentEmails:     make([]MockSentEmail, 0),
		OutreachEmails: make([]MockOutreachEmail, 0),
	}
}

func (m *MockEmailService) SendOtpEmail(to, otp, purpose, username string) error {
	m.SentEmails = append(m.SentEmails, MockSentEmail{
		To:       to,
		OTP:      otp,
		Purpose:  purpose,
		Username: username,
	})
	log.Printf("[MockEmailService] Sent OTP %s to %s for %s", otp, to, purpose)
	return nil
}

func (m *MockEmailService) SendOutreachEmail(to, subject, htmlBody string) error {
	if m.SendError != nil {
		return m.SendError
	}
	m.OutreachEmails = append(m.OutreachEmails, MockOutreachEmail{
		To:       to,
		Subject:  subject,
		HTMLBody: htmlBody,
	})
	log.Printf("[MockEmailService] Sent Outreach to %s: %s", to, subject)
	return nil
}
