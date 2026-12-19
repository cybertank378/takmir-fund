package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

type DonationRepository struct {
	txMgr *database.TxManager
}

func NewDonationRepository(txMgr *database.TxManager) *DonationRepository {
	return &DonationRepository{txMgr: txMgr}
}

func (r *DonationRepository) CreateCampaign(ctx context.Context, c entity.Campaign) (*entity.Campaign, error) {
	var created entity.Campaign
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `
			INSERT INTO campaigns (id, tenant_id, fund_id, title, slug, target_amount, start_at, end_at, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id, tenant_id, fund_id, title, slug, target_amount, collected_amount, start_at, end_at, status, created_at, updated_at
		`, c.ID, c.TenantID, c.FundID, c.Title, c.Slug, c.TargetAmount, c.StartAt, c.EndAt, string(c.Status)).Scan(
			&created.ID, &created.TenantID, &created.FundID, &created.Title, &created.Slug,
			&created.TargetAmount, &created.CollectedAmount, &created.StartAt, &created.EndAt,
			&status, &created.CreatedAt, &created.UpdatedAt,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return domain.ErrSlugAlreadyUsed
			}
			return err
		}
		created.Status = entity.CampaignStatus(status)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (r *DonationRepository) ListCampaigns(ctx context.Context, activeOnly bool) ([]entity.Campaign, error) {
	var out []entity.Campaign
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		query := `
			SELECT id, tenant_id, fund_id, title, slug, target_amount, collected_amount, start_at, end_at, status, created_at, updated_at
			FROM campaigns
		`
		if activeOnly {
			query += " WHERE status = 'ACTIVE'"
		}
		query += " ORDER BY created_at DESC"

		rows, err := tx.Query(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c entity.Campaign
			var status string
			if err := rows.Scan(
				&c.ID, &c.TenantID, &c.FundID, &c.Title, &c.Slug,
				&c.TargetAmount, &c.CollectedAmount, &c.StartAt, &c.EndAt,
				&status, &c.CreatedAt, &c.UpdatedAt,
			); err != nil {
				return err
			}
			c.Status = entity.CampaignStatus(status)
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (r *DonationRepository) GetCampaign(ctx context.Context, campaignID uuid.UUID) (*entity.Campaign, error) {
	var c entity.Campaign
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `
			SELECT id, tenant_id, fund_id, title, slug, target_amount, collected_amount, start_at, end_at, status, created_at, updated_at
			FROM campaigns WHERE id = $1
		`, campaignID).Scan(
			&c.ID, &c.TenantID, &c.FundID, &c.Title, &c.Slug,
			&c.TargetAmount, &c.CollectedAmount, &c.StartAt, &c.EndAt,
			&status, &c.CreatedAt, &c.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrCampaignNotFound
		}
		if err != nil {
			return err
		}
		c.Status = entity.CampaignStatus(status)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *DonationRepository) CreateDonation(ctx context.Context, d entity.Donation) (*entity.Donation, error) {
	var saved entity.Donation
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Idempotency check.
		existing, err := scanDonationByIdempotency(ctx, tx, d.IdempotencyKey)
		if err != nil {
			return err
		}
		if existing != nil {
			saved = *existing
			return nil
		}

		var provider, status string
		expiresAt := d.ExpiresAt
		if expiresAt.IsZero() {
			expiresAt = time.Now().UTC().Add(24 * time.Hour)
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO donations (
				id, tenant_id, campaign_id, fund_id, external_id, idempotency_key,
				donor_name, donor_phone, is_anonymous, amount, admin_fee,
				payment_method, payment_provider, payment_url, status, expires_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			RETURNING id, tenant_id, campaign_id, fund_id, external_id, idempotency_key,
			          donor_name, is_anonymous, amount, admin_fee, payment_method,
			          payment_provider, payment_url, status, paid_at, expires_at, created_at
		`, d.ID, d.TenantID, d.CampaignID, d.FundID, d.ExternalID, d.IdempotencyKey,
			d.DonorName, d.DonorPhone, d.IsAnonymous, d.Amount, d.AdminFee,
			d.PaymentMethod, string(d.PaymentProvider), d.PaymentURL, string(d.Status), expiresAt,
		).Scan(
			&saved.ID, &saved.TenantID, &saved.CampaignID, &saved.FundID, &saved.ExternalID, &saved.IdempotencyKey,
			&saved.DonorName, &saved.IsAnonymous, &saved.Amount, &saved.AdminFee, &saved.PaymentMethod,
			&provider, &saved.PaymentURL, &status, &saved.PaidAt, &saved.ExpiresAt, &saved.CreatedAt,
		)
		if err != nil {
			return err
		}
		saved.PaymentProvider = entity.PaymentProviderName(provider)
		saved.Status = entity.DonationStatus(status)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

func (r *DonationRepository) ProcessPaymentWebhook(ctx context.Context, params port.ProcessWebhookParams) (port.ProcessWebhookResult, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return port.ProcessWebhookResult{}, domain.ErrMissingTenantID
	}

	var res port.ProcessWebhookResult
	var stateTransitionErr error
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// 1. Anti-replay: insert webhook log with ON CONFLICT DO NOTHING.
		webhookLogID := uuid.Must(uuid.NewV7())
		tag, err := tx.Exec(ctx, `
			INSERT INTO payment_webhook_logs (id, tenant_id, provider, event_id, raw_payload, processed, processing_status)
			VALUES ($1, $2, $3, $4, $5, TRUE, 'PROCESSED')
			ON CONFLICT (tenant_id, provider, event_id) DO NOTHING
		`, webhookLogID, tenantID, string(params.Provider), params.EventID, params.RawPayload)
		if err != nil {
			return fmt.Errorf("insert payment_webhook_logs: %w", err)
		}
		if tag.RowsAffected() == 0 {
			res.Duplicate = true
			return nil
		}

		// 2. Lock donation row FOR UPDATE.
		var donationID, fundID uuid.UUID
		var campaignID *uuid.UUID
		var donorName, payMethod, currentStatusStr string
		var amount int64
		err = tx.QueryRow(ctx, `
			SELECT id, campaign_id, fund_id, donor_name, payment_method, amount, status
			FROM donations
			WHERE external_id = $1
			FOR UPDATE
		`, params.ExternalID).Scan(
			&donationID, &campaignID, &fundID, &donorName, &payMethod, &amount, &currentStatusStr,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrDonationNotFound
		}
		if err != nil {
			return err
		}

		currentStatus := entity.DonationStatus(currentStatusStr)
		res.DonationID = donationID
		res.Status = params.Status

		// Idempotency guard: PAID -> PAID is ignored safely without double-counting.
		if currentStatus == entity.DonationPaid && params.Status == entity.DonationPaid {
			_, _ = tx.Exec(ctx, `UPDATE payment_webhook_logs SET processing_status = 'IGNORED' WHERE id = $1`, webhookLogID)
			res.Duplicate = true
			res.Status = entity.DonationPaid
			return nil
		}

		// State Machine guard: prevent illegal transitions (e.g. EXPIRED/FAILED -> PAID).
		// Persist FAILED audit record in payment_webhook_logs and commit before returning error.
		if !currentStatus.CanTransitionTo(params.Status) {
			errMsg := fmt.Sprintf("illegal transition %s -> %s: manual reconciliation required", currentStatus, params.Status)
			_, _ = tx.Exec(ctx, `
				UPDATE payment_webhook_logs
				SET processing_status = 'FAILED', error_message = $1
				WHERE id = $2
			`, errMsg, webhookLogID)
			res.Status = currentStatus
			stateTransitionErr = domain.ErrInvalidStateTransition
			return nil
		}

		// 3. Update donation status.
		var paidAt *time.Time
		if params.Status == entity.DonationPaid {
			now := time.Now().UTC()
			paidAt = &now
		}
		if _, err := tx.Exec(ctx, `
			UPDATE donations
			SET status = $1, admin_fee = CASE WHEN $2 > 0 THEN $2 ELSE admin_fee END, paid_at = $3
			WHERE id = $4
		`, string(params.Status), params.AdminFee, paidAt, donationID); err != nil {
			return fmt.Errorf("update donation status: %w", err)
		}

		if params.Status != entity.DonationPaid {
			return nil
		}

		// 4. Atomically increment campaign collected_amount.
		var campaignTitle string
		if campaignID != nil {
			if err := tx.QueryRow(ctx, `
				UPDATE campaigns
				SET collected_amount = collected_amount + $1, updated_at = NOW()
				WHERE id = $2
				RETURNING title
			`, amount, *campaignID).Scan(&campaignTitle); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("increment campaign collected_amount: %w", err)
			}
		}

		// 5. Write `masjidfin.donation.paid` into outbox_events in the same transaction.
		netAmount := amount - params.AdminFee
		if netAmount < 0 {
			netAmount = 0
		}
		payload, err := json.Marshal(map[string]any{
			"donation_id":    donationID.String(),
			"tenant_id":      tenantID.String(),
			"fund_id":        fundID.String(),
			"campaign_id":    campaignID,
			"campaign_title": campaignTitle,
			"donor_name":     donorName,
			"amount":         amount,
			"admin_fee":      params.AdminFee,
			"net_amount":     netAmount,
			"payment_method": payMethod,
			"paid_at":        paidAt.Format(time.RFC3339),
		})
		if err != nil {
			return err
		}

		if _, err := messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
			TenantID:      tenantID,
			AggregateType: "donation",
			AggregateID:   donationID,
			EventType:     params.OutboxEventType,
			Payload:       payload,
		}); err != nil {
			return fmt.Errorf("insert donation.paid outbox event: %w", err)
		}

		return nil
	})
	if err != nil {
		return res, err
	}
	if stateTransitionErr != nil {
		return res, stateTransitionErr
	}
	return res, nil
}

func scanDonationByIdempotency(ctx context.Context, tx pgx.Tx, key string) (*entity.Donation, error) {
	var d entity.Donation
	var provider, status string
	err := tx.QueryRow(ctx, `
		SELECT id, tenant_id, campaign_id, fund_id, external_id, idempotency_key,
		       donor_name, is_anonymous, amount, admin_fee, payment_method,
		       payment_provider, payment_url, status, paid_at, created_at
		FROM donations WHERE idempotency_key = $1
	`, key).Scan(
		&d.ID, &d.TenantID, &d.CampaignID, &d.FundID, &d.ExternalID, &d.IdempotencyKey,
		&d.DonorName, &d.IsAnonymous, &d.Amount, &d.AdminFee, &d.PaymentMethod,
		&provider, &d.PaymentURL, &status, &d.PaidAt, &d.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.PaymentProvider = entity.PaymentProviderName(provider)
	d.Status = entity.DonationStatus(status)
	return &d, nil
}

func (r *DonationRepository) GetDonationByID(ctx context.Context, donationID uuid.UUID) (*entity.Donation, string, error) {
	var d entity.Donation
	var campaignTitle string
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var provider, status string
		err := tx.QueryRow(ctx, `
			SELECT d.id, d.tenant_id, d.campaign_id, d.fund_id, d.external_id, d.idempotency_key,
			       d.donor_name, d.is_anonymous, d.amount, d.admin_fee, d.payment_method,
			       d.payment_provider, COALESCE(d.payment_url, ''), d.status, d.paid_at, d.created_at,
			       COALESCE(c.title, '')
			FROM donations d
			LEFT JOIN campaigns c ON c.id = d.campaign_id
			WHERE d.id = $1
		`, donationID).Scan(
			&d.ID, &d.TenantID, &d.CampaignID, &d.FundID, &d.ExternalID, &d.IdempotencyKey,
			&d.DonorName, &d.IsAnonymous, &d.Amount, &d.AdminFee, &d.PaymentMethod,
			&provider, &d.PaymentURL, &status, &d.PaidAt, &d.CreatedAt,
			&campaignTitle,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrDonationNotFound
		}
		if err != nil {
			return err
		}
		d.PaymentProvider = entity.PaymentProviderName(provider)
		d.Status = entity.DonationStatus(status)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return &d, campaignTitle, nil
}

func (r *DonationRepository) ListPledges(ctx context.Context, status string) ([]entity.DonationPledge, error) {
	var out []entity.DonationPledge
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, fund_id, campaign_id, idempotency_key, donor_name,
			       amount, frequency, next_due_date, status, notes, created_by, created_at, updated_at
			FROM donation_pledges
			WHERE ($1 = '' OR status = $1)
			ORDER BY next_due_date ASC, created_at DESC
		`, status)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p entity.DonationPledge
			var freq, st string
			if err := rows.Scan(
				&p.ID, &p.TenantID, &p.FundID, &p.CampaignID, &p.IdempotencyKey, &p.DonorName,
				&p.Amount, &freq, &p.NextDueDate, &st, &p.Notes, &p.CreatedBy, &p.CreatedAt, &p.UpdatedAt,
			); err != nil {
				return err
			}
			p.Frequency = entity.PledgeFrequency(freq)
			p.Status = entity.PledgeStatus(st)
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

func (r *DonationRepository) CreatePledge(ctx context.Context, p entity.DonationPledge) (*entity.DonationPledge, error) {
	var saved entity.DonationPledge
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if p.IdempotencyKey != nil && *p.IdempotencyKey != "" {
			var freq, st string
			err := tx.QueryRow(ctx, `
				SELECT id, tenant_id, fund_id, campaign_id, idempotency_key, donor_name,
				       amount, frequency, next_due_date, status, notes, created_by, created_at, updated_at
				FROM donation_pledges
				WHERE idempotency_key = $1
			`, *p.IdempotencyKey).Scan(
				&saved.ID, &saved.TenantID, &saved.FundID, &saved.CampaignID, &saved.IdempotencyKey, &saved.DonorName,
				&saved.Amount, &freq, &saved.NextDueDate, &st, &saved.Notes, &saved.CreatedBy, &saved.CreatedAt, &saved.UpdatedAt,
			)
			if err == nil {
				saved.Frequency = entity.PledgeFrequency(freq)
				saved.Status = entity.PledgeStatus(st)
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}

		var freq, st string
		err := tx.QueryRow(ctx, `
			INSERT INTO donation_pledges (
				id, tenant_id, fund_id, campaign_id, idempotency_key, donor_name,
				donor_phone, donor_email, amount, frequency, next_due_date, status, notes, created_by
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			RETURNING id, tenant_id, fund_id, campaign_id, idempotency_key, donor_name,
			          amount, frequency, next_due_date, status, notes, created_by, created_at, updated_at
		`, p.ID, p.TenantID, p.FundID, p.CampaignID, p.IdempotencyKey, p.DonorName,
			p.DonorPhone, p.DonorEmail, p.Amount, string(p.Frequency), p.NextDueDate, string(p.Status), p.Notes, p.CreatedBy,
		).Scan(
			&saved.ID, &saved.TenantID, &saved.FundID, &saved.CampaignID, &saved.IdempotencyKey, &saved.DonorName,
			&saved.Amount, &freq, &saved.NextDueDate, &st, &saved.Notes, &saved.CreatedBy, &saved.CreatedAt, &saved.UpdatedAt,
		)
		if err != nil {
			return err
		}
		saved.Frequency = entity.PledgeFrequency(freq)
		saved.Status = entity.PledgeStatus(st)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}
