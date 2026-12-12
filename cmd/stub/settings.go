package main

import (
	"strings"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/config"
)

type settings struct {
	Port       string
	APIKey     string
	MailpitURL string
}

func loadSettings() settings {
	return settings{
		Port:       config.String("PORT", "3000"),
		APIKey:     config.String("API_KEY", ""),
		MailpitURL: strings.TrimSuffix(config.String("MAILPIT_URL", "http://mailpit:8025"), "/"),
	}
}
