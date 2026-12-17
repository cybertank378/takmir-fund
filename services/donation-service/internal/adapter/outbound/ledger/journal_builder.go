package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUnbalancedDonationJournal = errors.New("ledger poster: debit and credit totals are not equal")
	ErrInvalidDonationAmount     = errors.New("ledger poster: gross amount must be > 0 and fee must be >= 0 and < gross amount")
	ErrLedgerUnavailable         = errors.New("ledger poster: ledger-service temporarily unavailable")
	ErrLedgerRejected            = errors.New("ledger poster: ledger-service rejected journal")
)

// DonationPaidEvent represents the payload persisted in donation_db.outbox_events.
type DonationPaidEvent struct {
	OutboxID          uuid.UUID `json:"outbox_id"`
	DonationID        uuid.UUID `json:"donation_id"`
	TenantID          uuid.UUID `json:"tenant_id"`
	FundID            uuid.UUID `json:"fund_id"`
	CampaignTitle     string    `json:"campaign_title"`
	LedgerAccountCode string    `json:"ledger_account_code"`
	DonorName         string    `json:"donor_name"`
	GrossAmount       int64     `json:"amount"`
	GatewayFee        int64     `json:"admin_fee"`
	NetAmount         int64     `json:"net_amount"`
	PaymentMethod     string    `json:"payment_method"`
	PaidAt            time.Time `json:"paid_at"`
}

// LedgerJournalLine is a single debit or credit leg sent to ledger-service.
type LedgerJournalLine struct {
	AccountCode string `json:"account_code"`
	FundID      string `json:"fund_id"`
	Debit       int64  `json:"debit"`
	Credit      int64  `json:"credit"`
	Memo        string `json:"memo,omitempty"`
}

// LedgerJournalRequest is the JSON contract for POST /api/v1/ledger/journals.
type LedgerJournalRequest struct {
	TenantID        string              `json:"tenant_id"`
	SourceType      string              `json:"source_type"`
	SourceID        string              `json:"source_id"`
	TransactionDate string              `json:"transaction_date"`
	Description     string              `json:"description"`
	Lines           []LedgerJournalLine `json:"lines"`
}

// BuildDonationJournalPayload builds a balanced double-entry journal for a PAID donation:
//   - DR settlementAccountCode (e.g. 1102) = net_amount (gross - fee)
//   - DR feeAccountCode (e.g. 6105)        = gateway_fee (included only if gateway_fee > 0)
//   - CR revenueAccountCode (e.g. 4101)    = gross_amount
func BuildDonationJournalPayload(
	ev DonationPaidEvent,
	settlementAccountCode string,
	feeAccountCode string,
) (LedgerJournalRequest, error) {
	if ev.GrossAmount <= 0 || ev.GatewayFee < 0 || ev.GatewayFee >= ev.GrossAmount {
		return LedgerJournalRequest{}, ErrInvalidDonationAmount
	}
	if settlementAccountCode == "" {
		settlementAccountCode = "1102"
	}
	if feeAccountCode == "" {
		feeAccountCode = "6105"
	}
	revCode := ev.LedgerAccountCode
	if revCode == "" {
		revCode = "4101"
	}

	netAmount := ev.GrossAmount - ev.GatewayFee
	lines := make([]LedgerJournalLine, 0, 3)

	lines = append(lines, LedgerJournalLine{
		AccountCode: settlementAccountCode,
		FundID:      ev.FundID.String(),
		Debit:       netAmount,
		Credit:      0,
		Memo:        fmt.Sprintf("Settlement %s", ev.PaymentMethod),
	})

	if ev.GatewayFee > 0 {
		lines = append(lines, LedgerJournalLine{
			AccountCode: feeAccountCode,
			FundID:      ev.FundID.String(),
			Debit:       ev.GatewayFee,
			Credit:      0,
			Memo:        fmt.Sprintf("Biaya Payment Gateway %s", ev.PaymentMethod),
		})
	}

	lines = append(lines, LedgerJournalLine{
		AccountCode: revCode,
		FundID:      ev.FundID.String(),
		Debit:       0,
		Credit:      ev.GrossAmount,
		Memo:        fmt.Sprintf("Donasi %s (%s)", ev.CampaignTitle, ev.DonorName),
	})

	// Strict double-entry check (int64) before sending to ledger-service.
	var totalDebit, totalCredit int64
	for _, l := range lines {
		totalDebit += l.Debit
		totalCredit += l.Credit
	}
	if totalDebit != totalCredit || totalDebit != ev.GrossAmount {
		return LedgerJournalRequest{}, ErrUnbalancedDonationJournal
	}

	txDate := ev.PaidAt
	if txDate.IsZero() {
		txDate = time.Now().UTC()
	}

	return LedgerJournalRequest{
		TenantID:        ev.TenantID.String(),
		SourceType:      "DONATION",
		SourceID:        ev.DonationID.String(),
		TransactionDate: txDate.UTC().Format("2006-01-02"),
		Description:     fmt.Sprintf("Auto-posting Donasi %s via %s", ev.CampaignTitle, ev.PaymentMethod),
		Lines:           lines,
	}, nil
}

// HTTPLedgerPoster posts balanced donation journals to ledger-service with idempotency and retry.
type HTTPLedgerPoster struct {
	baseURL    string
	client     *http.Client
	maxRetries int
	baseDelay  time.Duration
}

func NewHTTPLedgerPoster(baseURL string, maxRetries int, baseDelay time.Duration) *HTTPLedgerPoster {
	if maxRetries <= 0 {
		maxRetries = 5
	}
	if baseDelay <= 0 {
		baseDelay = 200 * time.Millisecond
	}
	return &HTTPLedgerPoster{
		baseURL:    baseURL,
		client:     &http.Client{Timeout: 10 * time.Second},
		maxRetries: maxRetries,
		baseDelay:  baseDelay,
	}
}

// PostJournal sends POST /api/v1/ledger/journals with Idempotency-Key.
// HTTP 200, 201, and 409 Conflict (already recorded) are treated as successful publication.
func (p *HTTPLedgerPoster) PostJournal(ctx context.Context, idempotencyKey string, req LedgerJournalRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}

	var lastErr error
	for attempt := 0; attempt < p.maxRetries; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(p.baseDelay * (1 << (attempt - 1)))
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/api/v1/ledger/journals", bytes.NewReader(body))
		if err != nil {
			return err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Idempotency-Key", idempotencyKey)
		httpReq.Header.Set("X-Tenant-ID", req.TenantID)

		resp, err := p.client.Do(httpReq)
		if err != nil {
			lastErr = fmt.Errorf("%w: %v", ErrLedgerUnavailable, err)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()

		switch resp.StatusCode {
		case http.StatusOK, http.StatusCreated, http.StatusConflict:
			return nil
		default:
			if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
				lastErr = fmt.Errorf("%w: status %d", ErrLedgerUnavailable, resp.StatusCode)
				continue
			}
			return fmt.Errorf("%w: status %d", ErrLedgerRejected, resp.StatusCode)
		}
	}
	return lastErr
}
