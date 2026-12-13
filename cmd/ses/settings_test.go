package main

import (
	"strings"
	"testing"
	"time"
)

var sesVariables = []string{
	"PORT", "API_KEY", "AWS_DEFAULT_REGION", "AWS_REGION", "SES_ENDPOINT",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"SES_CONFIGURATION_SET", "MAIL_FROM", "QUEUE_DIR", "CONCURRENCY",
	"BATCH_WORKERS", "SEND_RATE", "SHUTDOWN_GRACE_MS", "SES_EVENTS_QUEUE_URL",
}

func clearSESEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range sesVariables {
		t.Setenv(name, "")
	}
}

func TestLoadSettingsDefaults(t *testing.T) {
	clearSESEnvironment(t)

	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Port != "3000" || s.QueueDir != "queue" || s.Region != "us-east-1" {
		t.Errorf("port, queue, region = %q, %q, %q", s.Port, s.QueueDir, s.Region)
	}
	if s.Endpoint != "https://email.us-east-1.amazonaws.com" {
		t.Errorf("endpoint = %q", s.Endpoint)
	}
	if s.Concurrency != 8 || s.BatchWorkers != 2 || s.SendRate != 0 {
		t.Errorf("concurrency, batch workers, send rate = %d, %d, %v", s.Concurrency, s.BatchWorkers, s.SendRate)
	}
	if s.ShutdownGrace != 8*time.Second {
		t.Errorf("shutdown grace = %v", s.ShutdownGrace)
	}
}

func TestLoadSettingsRegionFallsBackToAWSRegion(t *testing.T) {
	clearSESEnvironment(t)
	t.Setenv("AWS_REGION", "eu-west-1")

	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Region != "eu-west-1" || s.Endpoint != "https://email.eu-west-1.amazonaws.com" {
		t.Errorf("region, endpoint = %q, %q", s.Region, s.Endpoint)
	}
}

func TestLoadSettingsTrimsEndpointSlash(t *testing.T) {
	clearSESEnvironment(t)
	t.Setenv("SES_ENDPOINT", "http://127.0.0.1:9/")

	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Endpoint != "http://127.0.0.1:9" {
		t.Errorf("endpoint = %q", s.Endpoint)
	}
}

func TestLoadSettingsRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name     string
		variable string
		value    string
		mention  string
	}{
		{"zero concurrency", "CONCURRENCY", "0", "CONCURRENCY"},
		{"non-numeric concurrency", "CONCURRENCY", "many", "CONCURRENCY"},
		{"zero batch workers", "BATCH_WORKERS", "0", "BATCH_WORKERS"},
		{"negative send rate", "SEND_RATE", "-1", "SEND_RATE"},
		{"NaN send rate", "SEND_RATE", "NaN", "SEND_RATE"},
		{"infinite send rate", "SEND_RATE", "Inf", "SEND_RATE"},
		{"negative grace period", "SHUTDOWN_GRACE_MS", "-5", "SHUTDOWN_GRACE_MS"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearSESEnvironment(t)
			t.Setenv(c.variable, c.value)

			_, err := loadSettings()
			if err == nil || !strings.Contains(err.Error(), c.mention) {
				t.Errorf("loadSettings with %s=%s: err = %v; want an error naming %s", c.variable, c.value, err, c.mention)
			}
		})
	}
}

func TestLoadSettingsReportsEveryProblemAtOnce(t *testing.T) {
	clearSESEnvironment(t)
	t.Setenv("CONCURRENCY", "0")
	t.Setenv("BATCH_WORKERS", "0")

	_, err := loadSettings()
	if err == nil || !strings.Contains(err.Error(), "CONCURRENCY") || !strings.Contains(err.Error(), "BATCH_WORKERS") {
		t.Errorf("err = %v; want both problems reported", err)
	}
}
