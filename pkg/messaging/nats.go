package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/telemetry"
)

const (
	// DefaultStreamName is the primary JetStream stream for MasjidFin domain events.
	DefaultStreamName = "MASJIDFIN"
	// DefaultStreamSubject captures all MasjidFin domain event subjects.
	DefaultStreamSubject = "masjidfin.>"
)

// Publisher publishes domain events to NATS JetStream with Nats-Msg-Id deduplication.
type Publisher interface {
	Publish(ctx context.Context, subject string, payload []byte, msgID string) error
}

// MessageHandler processes an incoming JetStream message.
// Returning nil triggers Ack(); returning a non-nil error triggers NakWithDelay() for retry.
type MessageHandler func(ctx context.Context, msg jetstream.Msg) error

// Config holds NATS JetStream connection settings.
type Config struct {
	URL           string
	Name          string
	MaxReconnects int
	ReconnectWait time.Duration
}

// Client wraps a NATS connection and JetStream context and implements Publisher.
type Client struct {
	conn *nats.Conn
	js   jetstream.JetStream
	log  *slog.Logger
}

// Connect establishes a NATS connection and initializes the JetStream client.
func Connect(_ context.Context, cfg Config, log *slog.Logger) (*Client, error) {
	if cfg.URL == "" {
		return nil, errors.New("messaging: NATS URL is required")
	}
	if log == nil {
		log = slog.Default()
	}

	maxReconnects := cfg.MaxReconnects
	if maxReconnects == 0 {
		maxReconnects = -1 // unlimited reconnects by default
	}
	reconnectWait := cfg.ReconnectWait
	if reconnectWait <= 0 {
		reconnectWait = 2 * time.Second
	}

	opts := []nats.Option{
		nats.Name(cfg.Name),
		nats.MaxReconnects(maxReconnects),
		nats.ReconnectWait(reconnectWait),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				log.Warn("nats disconnected", slog.String("error", err.Error()))
			}
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			log.Info("nats reconnected", slog.String("url", nc.ConnectedUrl()))
		}),
	}

	nc, err := nats.Connect(cfg.URL, opts...)
	if err != nil {
		return nil, fmt.Errorf("messaging: connect nats: %w", err)
	}

	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("messaging: init jetstream: %w", err)
	}

	return &Client{
		conn: nc,
		js:   js,
		log:  log,
	}, nil
}

// JetStream exposes the underlying jetstream.JetStream interface.
func (c *Client) JetStream() jetstream.JetStream {
	return c.js
}

// EnsureDefaultStream ensures the primary MASJIDFIN stream (subjects: masjidfin.>) exists.
func (c *Client) EnsureDefaultStream(ctx context.Context) (jetstream.Stream, error) {
	return c.EnsureStream(ctx, jetstream.StreamConfig{
		Name:       DefaultStreamName,
		Subjects:   []string{DefaultStreamSubject},
		Storage:    jetstream.FileStorage,
		Retention:  jetstream.LimitsPolicy,
		Duplicates: 2 * time.Minute,
	})
}

// EnsureStream creates or updates a JetStream stream.
func (c *Client) EnsureStream(ctx context.Context, cfg jetstream.StreamConfig) (jetstream.Stream, error) {
	stream, err := c.js.CreateOrUpdateStream(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("messaging: ensure stream %q: %w", cfg.Name, err)
	}
	return stream, nil
}

// Publish publishes payload to subject with the Nats-Msg-Id header set to msgID for deduplication
// and injects W3C TraceContext headers for distributed tracing across NATS JetStream.
func (c *Client) Publish(ctx context.Context, subject string, payload []byte, msgID string) error {
	if subject == "" {
		return errors.New("messaging: subject is required")
	}
	var opts []jetstream.PublishOpt
	if msgID != "" {
		opts = append(opts, jetstream.WithMsgID(msgID))
	}
	msg := &nats.Msg{
		Subject: subject,
		Data:    payload,
		Header:  telemetry.InjectNATSHeaders(ctx, nil),
	}
	if _, err := c.js.PublishMsg(ctx, msg, opts...); err != nil {
		return fmt.Errorf("messaging: publish %q: %w", subject, err)
	}
	return nil
}

// ConsumerConfig defines parameters for creating a durable JetStream consumer.
type ConsumerConfig struct {
	StreamName    string
	DurableName   string
	FilterSubject string
	MaxDeliver    int
	AckWait       time.Duration
	NakDelay      time.Duration
}

// Consume creates or updates a durable JetStream pull consumer and delivers messages to handler
// with explicit Ack() on success and NakWithDelay() on failure.
func (c *Client) Consume(ctx context.Context, cfg ConsumerConfig, handler MessageHandler) (jetstream.ConsumeContext, error) {
	if handler == nil {
		return nil, errors.New("messaging: handler is required")
	}
	if cfg.StreamName == "" {
		cfg.StreamName = DefaultStreamName
	}
	if cfg.DurableName == "" {
		return nil, errors.New("messaging: durable consumer name is required")
	}
	if cfg.AckWait <= 0 {
		cfg.AckWait = 30 * time.Second
	}
	if cfg.NakDelay <= 0 {
		cfg.NakDelay = 5 * time.Second
	}
	if cfg.MaxDeliver <= 0 {
		cfg.MaxDeliver = 5
	}

	consumerCfg := jetstream.ConsumerConfig{
		Durable:       cfg.DurableName,
		FilterSubject: cfg.FilterSubject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       cfg.AckWait,
		MaxDeliver:    cfg.MaxDeliver,
	}

	return c.Subscribe(ctx, cfg.StreamName, consumerCfg, handler, cfg.NakDelay)
}

// Subscribe creates or updates a JetStream consumer using the full jetstream.ConsumerConfig
// and processes messages with manual Ack() / NakWithDelay().
func (c *Client) Subscribe(
	ctx context.Context,
	streamName string,
	consumerCfg jetstream.ConsumerConfig,
	handler MessageHandler,
	nakDelay ...time.Duration,
) (jetstream.ConsumeContext, error) {
	if handler == nil {
		return nil, errors.New("messaging: handler is required")
	}

	delay := 5 * time.Second
	if len(nakDelay) > 0 && nakDelay[0] > 0 {
		delay = nakDelay[0]
	}

	consumer, err := c.js.CreateOrUpdateConsumer(ctx, streamName, consumerCfg)
	if err != nil {
		return nil, fmt.Errorf("messaging: create consumer %q on stream %q: %w", consumerCfg.Durable, streamName, err)
	}

	cc, err := consumer.Consume(func(msg jetstream.Msg) {
		msgCtx := telemetry.ExtractNATSHeaders(ctx, msg.Headers())
		if err := handler(msgCtx, msg); err != nil {
			c.log.Error("messaging: handler failed, naking message",
				slog.String("subject", msg.Subject()),
				slog.String("error", err.Error()),
			)
			_ = msg.NakWithDelay(delay)
			return
		}
		if err := msg.Ack(); err != nil {
			c.log.Error("messaging: ack failed",
				slog.String("subject", msg.Subject()),
				slog.String("error", err.Error()),
			)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("messaging: consume stream %q: %w", streamName, err)
	}

	return cc, nil
}

// Close drains and closes the underlying NATS connection.
func (c *Client) Close() {
	if c == nil || c.conn == nil {
		return
	}
	if err := c.conn.Drain(); err != nil {
		c.conn.Close()
	}
}
