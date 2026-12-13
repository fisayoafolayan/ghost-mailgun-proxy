package main

import "testing"

func TestEventsQueueOffByDefault(t *testing.T) {
	clearSESEnvironment(t)
	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.EventsQueueURL != "" {
		t.Errorf("events queue = %q, want unset by default", s.EventsQueueURL)
	}
}

func TestEventsQueueURLMustBeHTTPS(t *testing.T) {
	clearSESEnvironment(t)
	t.Setenv("SES_EVENTS_QUEUE_URL", "http://sqs.eu-north-1.amazonaws.com/123/events")
	if _, err := loadSettings(); err == nil {
		t.Error("an http queue URL was accepted")
	}
}

func TestEventsQueueURLAccepted(t *testing.T) {
	clearSESEnvironment(t)
	t.Setenv("SES_EVENTS_QUEUE_URL", "https://sqs.eu-north-1.amazonaws.com/123/events")
	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.EventsQueueURL != "https://sqs.eu-north-1.amazonaws.com/123/events" {
		t.Errorf("events queue = %q", s.EventsQueueURL)
	}
}
