package sesevents

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sqs"
)

type Queue interface {
	Receive(ctx context.Context, max, waitSeconds int) ([]sqs.Message, error)
	Delete(ctx context.Context, receiptHandle string) error
}

type Store interface {
	RecordEvent(kind, messageID, providerID, severity, recipient string, at time.Time) error
	Suppress(address, reason string) error
}

type Poller struct {
	Queue Queue
	Store Store
}

const (
	batchSize   = 10
	waitSeconds = 20
	maxBackoff  = time.Minute
)

func (p *Poller) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		if err := p.Step(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("events: poll failed", "err", err, "retry_in", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = time.Second
	}
}

func (p *Poller) Step(ctx context.Context) error {
	msgs, err := p.Queue.Receive(ctx, batchSize, waitSeconds)
	if err != nil {
		return err
	}
	for _, m := range msgs {
		if err := p.handle(m); err != nil {
			slog.Error("events: could not store event; left for redelivery", "messageId", m.ID, "err", err)
			continue
		}
		if err := p.Queue.Delete(ctx, m.ReceiptHandle); err != nil {
			slog.Error("events: could not delete message", "messageId", m.ID, "err", err)
		}
	}
	return nil
}

func (p *Poller) handle(m sqs.Message) error {
	body, err := unwrap(m.Body)
	if err != nil {
		slog.Warn("events: discarding unreadable message", "messageId", m.ID, "err", err)
		return nil
	}
	events, err := Parse(body)
	if err != nil {
		slog.Warn("events: discarding unparsable event", "messageId", m.ID, "err", err)
		return nil
	}
	now := time.Now()
	for _, ev := range events {
		if err := p.Store.RecordEvent(ev.Kind, ev.MessageID, ev.ProviderID, ev.Severity, ev.Recipient, now); err != nil {
			return err
		}
		if ev.Suppress {
			if err := p.Store.Suppress(ev.Recipient, ev.Reason); err != nil {
				return err
			}
			slog.Info("events: recipient suppressed", "kind", ev.Kind, "messageId", ev.MessageID)
		}
	}
	return nil
}

func unwrap(body string) (string, error) {
	var env struct {
		Type    string `json:"Type"`
		Message string `json:"Message"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		return "", err
	}
	if env.Type == "Notification" {
		return env.Message, nil
	}
	return body, nil
}
