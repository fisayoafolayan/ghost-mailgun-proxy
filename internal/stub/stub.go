package stub

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/mailpit"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

type Stub struct {
	Mailpit *mailpit.Client
}

func (s Stub) Submit(ctx context.Context, domain string, b payload.Batch) (int, any) {
	if len(b.Recipients) == 0 {
		return http.StatusBadRequest, map[string]string{"message": "no recipients"}
	}

	slog.Info("batch", "domain", domain, "recipients", len(b.Recipients))

	var ids, failed []string
	for i, addr := range b.Recipients {
		id, err := s.Mailpit.Send(ctx, toMailpit(b.Message(addr)))
		if err != nil {
			slog.Warn("send failed", "recipient", i+1, "err", err)
			failed = append(failed, addr)
			continue
		}
		ids = append(ids, id)
	}

	if len(failed) > 0 {
		return http.StatusBadGateway, map[string]any{
			"message": "some recipients were not delivered to mailpit",
			"failed":  failed,
		}
	}
	return http.StatusOK, map[string]string{
		"id":      "<" + ids[0] + "@local-proxy>",
		"message": "Queued. Thank you.",
	}
}

func toMailpit(m payload.Message) mailpit.Message {
	out := mailpit.Message{
		From:    mailpit.ParseAddress(m.From),
		To:      []mailpit.Address{mailpit.ParseAddress(m.To)},
		Subject: m.Subject,
		HTML:    m.HTML,
		Text:    m.Text,
	}
	if out.Subject == "" {
		out.Subject = "(no subject)"
	}
	for _, a := range m.Attachments {
		out.Attachments = append(out.Attachments, mailpit.Attachment{
			Filename:    a.Filename,
			ContentType: a.ContentType,
			Content:     base64.StdEncoding.EncodeToString(a.Content),
		})
	}
	return out
}
