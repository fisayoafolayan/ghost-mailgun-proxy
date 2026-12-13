package main

import (
	"errors"
	"math"
	"strings"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/config"
	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sigv4"
)

type settings struct {
	Port             string
	APIKey           string
	Region           string
	Endpoint         string
	Credentials      sigv4.Credentials
	ConfigurationSet string
	MailFrom         string
	QueueDir         string
	Concurrency      int
	BatchWorkers     int
	SendRate         float64
	ShutdownGrace    time.Duration
	EventsQueueURL   string
}

func loadSettings() (settings, error) {
	region := config.String("AWS_DEFAULT_REGION", config.String("AWS_REGION", "us-east-1"))
	s := settings{
		Port:   config.String("PORT", "3000"),
		APIKey: config.String("API_KEY", ""),
		Region: region,
		Endpoint: strings.TrimSuffix(
			config.String("SES_ENDPOINT", "https://email."+region+".amazonaws.com"), "/"),
		Credentials: sigv4.Credentials{
			AccessKeyID:     config.String("AWS_ACCESS_KEY_ID", ""),
			SecretAccessKey: config.String("AWS_SECRET_ACCESS_KEY", ""),
			SessionToken:    config.String("AWS_SESSION_TOKEN", ""),
		},
		ConfigurationSet: config.String("SES_CONFIGURATION_SET", ""),
		MailFrom:         config.String("MAIL_FROM", ""),
		QueueDir:         config.String("QUEUE_DIR", "queue"),
	}

	var err error
	if s.Concurrency, err = config.Int("CONCURRENCY", 8); err != nil {
		return settings{}, err
	}
	if s.BatchWorkers, err = config.Int("BATCH_WORKERS", 2); err != nil {
		return settings{}, err
	}
	if s.SendRate, err = config.Float("SEND_RATE", 0); err != nil {
		return settings{}, err
	}
	graceMS, err := config.Int("SHUTDOWN_GRACE_MS", 8000)
	if err != nil {
		return settings{}, err
	}
	s.ShutdownGrace = time.Duration(graceMS) * time.Millisecond

	s.EventsQueueURL = config.String("SES_EVENTS_QUEUE_URL", "")
	if s.EventsQueueURL != "" && !strings.HasPrefix(s.EventsQueueURL, "https://") {
		return settings{}, errors.New("SES_EVENTS_QUEUE_URL must be an https URL")
	}

	if err := s.validate(); err != nil {
		return settings{}, err
	}
	return s, nil
}

func (s settings) validate() error {
	var problems []error
	if s.Concurrency < 1 {
		problems = append(problems, errors.New("CONCURRENCY must be at least 1"))
	}
	if s.BatchWorkers < 1 {
		problems = append(problems, errors.New("BATCH_WORKERS must be at least 1"))
	}
	if math.IsNaN(s.SendRate) || math.IsInf(s.SendRate, 0) || s.SendRate < 0 {
		problems = append(problems, errors.New("SEND_RATE must be a finite number, 0 or greater"))
	}
	if s.ShutdownGrace < 0 {
		problems = append(problems, errors.New("SHUTDOWN_GRACE_MS must not be negative"))
	}
	return errors.Join(problems...)
}
