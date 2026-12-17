package waha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

// Config configures the WAHA Self-Hosted WhatsApp Gateway client (`takmir-waha-gateway:4008`).
type Config struct {
	BaseURL    string
	APIKey     string
	Session    string
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Client sends WhatsApp text notifications via WAHA Self-Hosted (`POST /api/sendText`).
type Client struct {
	baseURL    string
	apiKey     string
	session    string
	httpClient *http.Client
	log        *slog.Logger
}

func NewClient(cfg Config) (*Client, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("waha: BaseURL is required")
	}
	session := strings.TrimSpace(cfg.Session)
	if session == "" {
		session = "default"
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Client{
		baseURL:    baseURL,
		apiKey:     cfg.APIKey,
		session:    session,
		httpClient: httpClient,
		log:        log,
	}, nil
}

// SendText sends a WhatsApp message to rawPhone via WAHA Self-Hosted.
// Raw phone numbers are NEVER logged (always masked via entity.MaskPhone).
func (c *Client) SendText(ctx context.Context, rawPhone, text string) error {
	chatID := entity.NormalizeIndonesiaPhone(rawPhone)
	if chatID == "" {
		return errors.New("waha: invalid recipient phone number")
	}

	body, err := json.Marshal(map[string]string{
		"session": c.session,
		"chatId":  chatID,
		"text":    text,
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/sendText", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("waha: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-Api-Key", c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("waha: sendText request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("waha: unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	c.log.Info("waha whatsapp message sent",
		slog.String("session", c.session),
		slog.String("recipient", entity.MaskPhone(rawPhone)),
	)
	return nil
}
