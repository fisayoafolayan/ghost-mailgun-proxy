package main

import "testing"

func TestLoadSettingsDefaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("API_KEY", "")
	t.Setenv("MAILPIT_URL", "")

	s := loadSettings()
	if s.Port != "3000" || s.MailpitURL != "http://mailpit:8025" || s.APIKey != "" {
		t.Errorf("settings = %+v", s)
	}
}

func TestLoadSettingsTrimsMailpitSlash(t *testing.T) {
	t.Setenv("MAILPIT_URL", "http://127.0.0.1:8025/")

	if got := loadSettings().MailpitURL; got != "http://127.0.0.1:8025" {
		t.Errorf("MailpitURL = %q", got)
	}
}
