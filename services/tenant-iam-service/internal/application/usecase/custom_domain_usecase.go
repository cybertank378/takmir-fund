package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/masjidfin/backend/pkg/tenantctx"
	dnsadapter "github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/outbound/dns"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/port"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

const (
	defaultBaseDomain        = "ltmnukotatangerang.com"
	defaultCNAMETargetDomain = "cname.ltmnukotatangerang.com"
	verifyTXTPrefix          = "_takmiramanah-verify."
)

var fqdnLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func (uc *TenantUseCase) resolvedBaseDomain() string {
	if b := strings.ToLower(strings.Trim(strings.TrimSpace(uc.baseDomain), ".")); b != "" {
		return b
	}
	return defaultBaseDomain
}

func (uc *TenantUseCase) resolvedCNAMETarget() string {
	if c := strings.ToLower(strings.Trim(strings.TrimSpace(uc.cnameTargetDomain), ".")); c != "" {
		return c
	}
	return defaultCNAMETargetDomain
}

func (uc *TenantUseCase) resolvedDNSResolver() port.DNSResolverPort {
	if uc.dnsResolver != nil {
		return uc.dnsResolver
	}
	return dnsadapter.NewNetDNSResolver(4 * time.Second)
}

// ValidateAndNormalizeCustomDomain normalizes a custom domain to lowercase FQDN and rejects
// localhost, IP addresses, malformed domains, and internal platform subdomains (*.baseDomain).
func ValidateAndNormalizeCustomDomain(raw, baseDomain string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	d = strings.TrimSuffix(d, ".")
	if d == "" || len(d) > 253 || strings.ContainsAny(d, "/:?@# \t\r\n") {
		return "", fmt.Errorf("%w: format domain tidak valid", domain.ErrInvalidCustomDomain)
	}
	if d == "localhost" || strings.HasSuffix(d, ".localhost") || strings.HasSuffix(d, ".local") {
		return "", fmt.Errorf("%w: localhost tidak diperbolehkan", domain.ErrInvalidCustomDomain)
	}
	if net.ParseIP(d) != nil {
		return "", fmt.Errorf("%w: alamat IP tidak diperbolehkan sebagai custom domain", domain.ErrInvalidCustomDomain)
	}
	base := strings.ToLower(strings.Trim(strings.TrimSpace(baseDomain), "."))
	if base != "" && (d == base || strings.HasSuffix(d, "."+base)) {
		return "", fmt.Errorf("%w: subdomain internal %s tidak boleh didaftarkan sebagai custom domain", domain.ErrInvalidCustomDomain, base)
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("%w: domain harus berupa FQDN lengkap (contoh: keuangan.masjid.or.id)", domain.ErrInvalidCustomDomain)
	}
	for _, lbl := range labels {
		if !fqdnLabelPattern.MatchString(lbl) {
			return "", fmt.Errorf("%w: label domain %q tidak valid", domain.ErrInvalidCustomDomain, lbl)
		}
	}
	if len(labels[len(labels)-1]) < 2 {
		return "", fmt.Errorf("%w: TLD domain tidak valid", domain.ErrInvalidCustomDomain)
	}
	return d, nil
}

func generateCustomDomainVerifyToken() string {
	var b [10]byte
	_, _ = rand.Read(b[:])
	return "takmiramanah-verify=" + hex.EncodeToString(b[:])
}

func (uc *TenantUseCase) checkCustomDomainEntitlement(ctx context.Context, cfg *entity.TenantConfig) error {
	planCode := cfg.PlanCode
	subStatus := cfg.SubscriptionStatus
	if full, err := uc.repo.GetTenantByID(ctx, cfg.TenantID); err == nil && full != nil {
		if full.PlanCode != "" {
			planCode = full.PlanCode
		}
		if full.SubscriptionStatus != "" {
			subStatus = full.SubscriptionStatus
		}
	}
	if !entity.CanUseFeature(entity.NormalizePlanCode(planCode), subStatus, "custom_domain") {
		return fmt.Errorf("Fitur Custom Domain memerlukan paket PRO atau ENTERPRISE: %w", domain.ErrPlanUpgradeRequired)
	}
	return nil
}

// SetCustomDomain registers or updates a mosque's custom domain and sets status to PENDING_DNS (OWNER only, PRO/ENTERPRISE).
func (uc *TenantUseCase) SetCustomDomain(ctx context.Context, rawDomain, verifyToken string) (*entity.EnrichedTenantProfile, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}

	current, err := uc.repo.GetTenantConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := uc.checkCustomDomainEntitlement(ctx, current); err != nil {
		return nil, err
	}

	normalized, err := ValidateAndNormalizeCustomDomain(rawDomain, uc.resolvedBaseDomain())
	if err != nil {
		return nil, err
	}

	token := strings.TrimSpace(verifyToken)
	if token == "" {
		token = generateCustomDomainVerifyToken()
	}

	oldDomain := ""
	if current.CustomDomain != nil {
		oldDomain = strings.ToLower(strings.TrimSpace(*current.CustomDomain))
	}

	updated, err := uc.repo.UpdateCustomDomainState(
		ctx,
		current.TenantID,
		&normalized,
		string(entity.CustomDomainPendingDNS),
		&token,
		nil,
	)
	if err != nil {
		return nil, err
	}
	if updated.PlanCode == "" {
		updated.PlanCode = current.PlanCode
	}
	if updated.SubscriptionStatus == "" {
		updated.SubscriptionStatus = current.SubscriptionStatus
	}

	if uc.cacheInvalidator != nil {
		if oldDomain != "" && oldDomain != normalized {
			_ = uc.cacheInvalidator.InvalidateDomain(ctx, oldDomain)
		}
		_ = uc.cacheInvalidator.InvalidateDomain(ctx, normalized)
	}

	return uc.enrichProfile(ctx, updated, nil), nil
}

// VerifyCustomDomain verifies CNAME + TXT DNS records for the tenant's configured custom domain (OWNER only).
func (uc *TenantUseCase) VerifyCustomDomain(ctx context.Context) (*entity.EnrichedTenantProfile, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}

	current, err := uc.repo.GetTenantConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := uc.checkCustomDomainEntitlement(ctx, current); err != nil {
		return nil, err
	}
	if current.CustomDomain == nil || strings.TrimSpace(*current.CustomDomain) == "" {
		return nil, domain.ErrCustomDomainNotConfigured
	}

	customDomain := strings.ToLower(strings.TrimSpace(*current.CustomDomain))
	expectedToken := ""
	if current.CustomDomainVerifyToken != nil {
		expectedToken = strings.TrimSpace(*current.CustomDomainVerifyToken)
	}
	if expectedToken == "" {
		return nil, fmt.Errorf("%w: token verifikasi TXT belum tersedia, silakan simpan ulang custom domain", domain.ErrDNSVerificationFailed)
	}

	resolver := uc.resolvedDNSResolver()
	expectedCNAME := uc.resolvedCNAMETarget()
	txtHost := verifyTXTPrefix + customDomain

	var diagnostics []string

	// 1. Check TXT record at _takmiramanah-verify.<custom_domain>
	txtMatched := false
	txtRecords, txtErr := resolver.LookupTXT(ctx, txtHost)
	if txtErr != nil {
		diagnostics = append(diagnostics, fmt.Sprintf("TXT record %s belum terdeteksi (%v)", txtHost, txtErr))
	} else {
		for _, rec := range txtRecords {
			if strings.Contains(strings.TrimSpace(rec), expectedToken) {
				txtMatched = true
				break
			}
		}
		if !txtMatched {
			diagnostics = append(diagnostics, fmt.Sprintf("TXT record %s ditemukan tetapi tidak memuat token %q", txtHost, expectedToken))
		}
	}

	// 2. Check CNAME record at <custom_domain>
	cnameMatched := false
	cnameTarget, cnameErr := resolver.LookupCNAME(ctx, customDomain)
	if cnameErr != nil {
		diagnostics = append(diagnostics, fmt.Sprintf("CNAME record %s belum terdeteksi (%v)", customDomain, cnameErr))
	} else {
		gotCNAME := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cnameTarget), "."))
		if gotCNAME == expectedCNAME {
			cnameMatched = true
		} else {
			diagnostics = append(diagnostics, fmt.Sprintf("CNAME record %s mengarah ke %q, seharusnya %q", customDomain, gotCNAME, expectedCNAME))
		}
	}

	if !txtMatched || !cnameMatched {
		_, _ = uc.repo.UpdateCustomDomainState(
			ctx,
			current.TenantID,
			&customDomain,
			string(entity.CustomDomainFailed),
			&expectedToken,
			nil,
		)
		return nil, fmt.Errorf("%w: %s", domain.ErrDNSVerificationFailed, strings.Join(diagnostics, "; "))
	}

	now := time.Now().UTC()
	updated, err := uc.repo.UpdateCustomDomainState(
		ctx,
		current.TenantID,
		&customDomain,
		string(entity.CustomDomainVerified),
		&expectedToken,
		&now,
	)
	if err != nil {
		return nil, err
	}
	if updated.PlanCode == "" {
		updated.PlanCode = current.PlanCode
	}
	if updated.SubscriptionStatus == "" {
		updated.SubscriptionStatus = current.SubscriptionStatus
	}

	if uc.cacheInvalidator != nil {
		_ = uc.cacheInvalidator.InvalidateDomain(ctx, customDomain)
	}

	return uc.enrichProfile(ctx, updated, nil), nil
}

// RemoveCustomDomain clears a tenant's custom domain configuration and resets status to UNCONFIGURED (OWNER only).
func (uc *TenantUseCase) RemoveCustomDomain(ctx context.Context) (*entity.EnrichedTenantProfile, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}

	current, err := uc.repo.GetTenantConfig(ctx)
	if err != nil {
		return nil, err
	}

	oldDomain := ""
	if current.CustomDomain != nil {
		oldDomain = strings.ToLower(strings.TrimSpace(*current.CustomDomain))
	}

	updated, err := uc.repo.UpdateCustomDomainState(
		ctx,
		current.TenantID,
		nil,
		string(entity.CustomDomainUnconfigured),
		nil,
		nil,
	)
	if err != nil {
		return nil, err
	}
	if updated.PlanCode == "" {
		updated.PlanCode = current.PlanCode
	}
	if updated.SubscriptionStatus == "" {
		updated.SubscriptionStatus = current.SubscriptionStatus
	}

	if uc.cacheInvalidator != nil && oldDomain != "" {
		_ = uc.cacheInvalidator.InvalidateDomain(ctx, oldDomain)
	}

	return uc.enrichProfile(ctx, updated, nil), nil
}

// GetTenantByDomain resolves a VERIFIED custom domain to its TenantConfig (used by gRPC GetTenantByDomain).
func (uc *TenantUseCase) GetTenantByDomain(ctx context.Context, rawDomain string) (*entity.TenantConfig, error) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawDomain), "."))
	if d == "" {
		return nil, domain.ErrInvalidCustomDomain
	}
	return uc.repo.GetTenantByCustomDomain(ctx, d)
}

// GetPublicIdentityByDomain resolves a VERIFIED & ACTIVE custom domain to its PublicTenantIdentity
// (used by GET /api/v1/public/domains/check for On-Demand TLS & BFF domain lookup).
func (uc *TenantUseCase) GetPublicIdentityByDomain(ctx context.Context, rawDomain string) (*entity.PublicTenantIdentity, error) {
	cfg, err := uc.GetTenantByDomain(ctx, rawDomain)
	if err != nil {
		return nil, domain.ErrDomainNotVerified
	}
	if cfg.Status != entity.TenantStatusActive {
		return nil, domain.ErrDomainNotVerified
	}
	return &entity.PublicTenantIdentity{
		TenantID:   cfg.TenantID,
		Slug:       cfg.Slug,
		MosqueName: cfg.MosqueName,
		MosqueCode: cfg.MosqueCode,
		MosqueType: cfg.MosqueType,
		Region:     cfg.Region,
		Status:     cfg.Status,
	}, nil
}
