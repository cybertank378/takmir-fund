package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/masjidfin/backend/services/donation-service/internal/domain"
)

// RetryConfig configures timeout and exponential backoff for gateway HTTP calls.
type RetryConfig struct {
	Timeout    time.Duration
	MaxRetries int
	BaseDelay  time.Duration
}

type retryHTTPClient struct {
	client     *http.Client
	maxRetries int
	baseDelay  time.Duration
}

func newRetryHTTPClient(httpClient *http.Client, cfg RetryConfig) *retryHTTPClient {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	maxRetries := cfg.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	baseDelay := cfg.BaseDelay
	if baseDelay <= 0 {
		baseDelay = 100 * time.Millisecond
	}
	return &retryHTTPClient{
		client:     httpClient,
		maxRetries: maxRetries,
		baseDelay:  baseDelay,
	}
}

// doJSON sends a POST JSON request with Basic Auth, retrying transient network errors and 5xx/429
// using exponential backoff. 4xx client errors are mapped immediately to domain.ErrGatewayRejected.
func (c *retryHTTPClient) doJSON(
	ctx context.Context,
	method, url string,
	basicUser string,
	extraHeaders map[string]string,
	reqBody any,
	respTarget any,
) error {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal gateway request: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			delay := c.baseDelay * (1 << (attempt - 1))
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return fmt.Errorf("%w: %v", domain.ErrGatewayUnavailable, ctx.Err())
			case <-timer.C:
			}
		}

		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("build gateway request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if basicUser != "" {
			req.SetBasicAuth(basicUser, "")
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}

		resp, err := c.client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("%w: %v", domain.ErrGatewayUnavailable, err)
			continue
		}

		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("%w: read body: %v", domain.ErrGatewayUnavailable, readErr)
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if respTarget != nil && len(respBytes) > 0 {
				if err := json.Unmarshal(respBytes, respTarget); err != nil {
					return fmt.Errorf("%w: decode response: %v", domain.ErrGatewayUnavailable, err)
				}
			}
			return nil
		}

		// Retryable: 429 Too Many Requests or 5xx Server Error.
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("%w: status %d", domain.ErrGatewayUnavailable, resp.StatusCode)
			continue
		}

		// Non-retryable 4xx client/business error from Payment Gateway.
		return fmt.Errorf("%w: status %d: %s", domain.ErrGatewayRejected, resp.StatusCode, string(respBytes))
	}

	return lastErr
}
