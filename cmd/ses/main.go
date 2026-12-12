package main

import (
	"log/slog"
	"os"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/httpapi"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/serve"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/ses"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/spool"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	s, err := loadSettings()
	if err != nil {
		return err
	}
	if s.Credentials.AccessKeyID == "" || s.Credentials.SecretAccessKey == "" {
		slog.Warn("AWS credentials are unset; every SES send will fail until they are set")
	}

	queueSpool, err := spool.Open(s.QueueDir)
	if err != nil {
		return err
	}
	defer queueSpool.Close()

	relay, err := ses.NewRelay(ses.NewClient(ses.Config{
		Region:           s.Region,
		Endpoint:         s.Endpoint,
		ConfigurationSet: s.ConfigurationSet,
		Credentials:      s.Credentials,
	}), ses.Options{
		MailFrom:     s.MailFrom,
		Concurrency:  s.Concurrency,
		SendRate:     s.SendRate,
		BatchWorkers: s.BatchWorkers,
		Spool:        queueSpool,
	})
	if err != nil {
		return err
	}

	handler := httpapi.New(httpapi.Options{
		APIKey: s.APIKey,
		Health: map[string]string{"ok": "true", "transport": "ses", "region": s.Region, "endpoint": s.Endpoint},
		Submit: relay.Submit,
	})

	return serve.Run(":"+s.Port, handler, s.ShutdownGrace, relay.Drain)
}
