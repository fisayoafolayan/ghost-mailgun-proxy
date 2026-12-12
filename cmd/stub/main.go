package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/httpapi"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/mailpit"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/serve"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/stub"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	s := loadSettings()

	local := stub.Stub{Mailpit: &mailpit.Client{
		BaseURL: s.MailpitURL,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}}

	handler := httpapi.New(httpapi.Options{
		APIKey: s.APIKey,
		Health: map[string]string{"ok": "true", "mailpit": s.MailpitURL},
		Submit: local.Submit,
	})

	return serve.Run(":"+s.Port, handler, 8*time.Second, nil)
}
