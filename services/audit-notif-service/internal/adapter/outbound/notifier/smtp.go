package notifier

import (
	"context"
	"errors"
	"fmt"
	"net/smtp"
	"strings"
	"time"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
)

// SMTPConfig holds SMTP server credentials for outbound HTML/text email delivery.
type SMTPConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
}

// SMTPSendFunc allows injecting a custom transport in unit tests.
type SMTPSendFunc func(addr string, a smtp.Auth, from string, to []string, msg []byte) error

// SMTPAdapter implements port.NotificationPort for EMAIL notifications.
type SMTPAdapter struct {
	cfg    SMTPConfig
	sendFn SMTPSendFunc
}

func NewSMTPAdapter(cfg SMTPConfig, sendFn SMTPSendFunc) *SMTPAdapter {
	if sendFn == nil {
		sendFn = smtp.SendMail
	}
	return &SMTPAdapter{cfg: cfg, sendFn: sendFn}
}

func (a *SMTPAdapter) Channel() port.NotificationChannel {
	return port.ChannelEmail
}

func (a *SMTPAdapter) Send(ctx context.Context, msg port.NotificationMessage) (port.ProviderResponse, error) {
	if err := ctx.Err(); err != nil {
		return port.ProviderResponse{}, err
	}
	if strings.TrimSpace(msg.Recipient) == "" {
		return port.ProviderResponse{}, errors.New("smtp: recipient email is required")
	}

	addr := fmt.Sprintf("%s:%s", a.cfg.Host, a.cfg.Port)
	var auth smtp.Auth
	if a.cfg.Username != "" {
		auth = smtp.PlainAuth("", a.cfg.Username, a.cfg.Password, a.cfg.Host)
	}

	contentType := "text/plain; charset=UTF-8"
	body := msg.TextBody
	if msg.HTMLBody != "" {
		contentType = "text/html; charset=UTF-8"
		body = msg.HTMLBody
	}

	mime := fmt.Sprintf(
		"From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: %s\r\n\r\n%s",
		a.cfg.From, msg.Recipient, msg.Subject, contentType, body,
	)

	if err := a.sendFn(addr, auth, a.cfg.From, []string{msg.Recipient}, []byte(mime)); err != nil {
		return port.ProviderResponse{}, fmt.Errorf("smtp send: %w", err)
	}

	return port.ProviderResponse{
		Provider:  "smtp",
		RawStatus: "ACCEPTED",
		SentAt:    time.Now().UTC(),
	}, nil
}
