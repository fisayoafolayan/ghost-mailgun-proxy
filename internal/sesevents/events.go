package sesevents

import (
	"encoding/json"
	"errors"
)

type Event struct {
	Kind       string
	MessageID  string
	ProviderID string
	Severity   string
	Recipient  string
	Suppress   bool
	Reason     string
}

type sesEvent struct {
	EventType        string `json:"eventType"`
	NotificationType string `json:"notificationType"`
	Mail             struct {
		MessageID     string   `json:"messageId"`
		Destination   []string `json:"destination"`
		CommonHeaders struct {
			MessageID string `json:"messageId"`
		} `json:"commonHeaders"`
	} `json:"mail"`
	Bounce *struct {
		BounceType        string `json:"bounceType"`
		BouncedRecipients []struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"bouncedRecipients"`
	} `json:"bounce"`
	Complaint *struct {
		ComplainedRecipients []struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"complainedRecipients"`
	} `json:"complaint"`
	Delivery *struct {
		Recipients []string `json:"recipients"`
	} `json:"delivery"`
	Open *struct{} `json:"open"`
}

func Parse(message string) ([]Event, error) {
	var e sesEvent
	if err := json.Unmarshal([]byte(message), &e); err != nil {
		return nil, err
	}
	kind := e.EventType
	if kind == "" {
		kind = e.NotificationType
	}
	id := e.Mail.MessageID
	provider := e.Mail.CommonHeaders.MessageID
	if provider == "" {
		provider = id
	}
	var out []Event
	switch kind {
	case "Bounce":
		if e.Bounce == nil {
			return nil, errors.New("bounce event without bounce")
		}
		permanent := e.Bounce.BounceType == "Permanent"
		severity := "temporary"
		if permanent {
			severity = "permanent"
		}
		for _, r := range e.Bounce.BouncedRecipients {
			out = append(out, Event{Kind: kind, MessageID: id, ProviderID: provider, Severity: severity,
				Recipient: r.EmailAddress, Suppress: permanent, Reason: "bounce"})
		}
	case "Complaint":
		if e.Complaint == nil {
			return nil, errors.New("complaint event without complaint")
		}
		for _, r := range e.Complaint.ComplainedRecipients {
			out = append(out, Event{Kind: kind, MessageID: id, ProviderID: provider,
				Recipient: r.EmailAddress, Suppress: true, Reason: "complaint"})
		}
	case "Delivery":
		if e.Delivery == nil {
			return nil, errors.New("delivery event without delivery")
		}
		for _, addr := range e.Delivery.Recipients {
			out = append(out, Event{Kind: kind, MessageID: id, ProviderID: provider, Recipient: addr})
		}
	case "Open":
		if e.Open == nil {
			return nil, errors.New("open event without open")
		}
		for _, addr := range e.Mail.Destination {
			out = append(out, Event{Kind: kind, MessageID: id, ProviderID: provider, Recipient: addr})
		}
	}
	return out, nil
}
