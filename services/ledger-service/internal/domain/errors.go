package domain

import "errors"

var (
	ErrUnbalancedJournal    = errors.New("journal debit and credit must be balanced")
	ErrInsufficientLines    = errors.New("journal must contain at least two lines")
	ErrInvalidLineAmount    = errors.New("journal line must have either positive debit or positive credit, not both")
	ErrInvalidAmount        = errors.New("transaction amount must be greater than zero")
	ErrPeriodClosed         = errors.New("fiscal period is already closed")
	ErrInsufficientFund     = errors.New("insufficient restricted fund balance")
	ErrDuplicateIdempotency = errors.New("duplicate idempotency key")
	ErrMissingIdempotency   = errors.New("idempotency key is required")
	ErrInvalidTransfer      = errors.New("transfer requires two distinct asset accounts")
	ErrInvalidAccountType   = errors.New("account type is not valid for this transaction")
	ErrFundNotFound         = errors.New("fund not found")
	ErrAccountNotFound      = errors.New("account not found")
	ErrJournalNotFound      = errors.New("journal entry not found")
	ErrJournalNotPending    = errors.New("journal entry is not in PENDING_APPROVAL status")
	ErrJournalNotPosted     = errors.New("only POSTED journal entries can be reversed")
	ErrAlreadyReversed      = errors.New("journal entry has already been reversed")
	ErrInactiveAccount      = errors.New("account is inactive")
	ErrForbiddenRole        = errors.New("insufficient finance role permission")
	ErrMissingTenantID      = errors.New("missing tenant_id in context")
	ErrMissingUserID        = errors.New("missing user_id in context")
	ErrInvalidPeriod        = errors.New("invalid fiscal period year or month")
)
