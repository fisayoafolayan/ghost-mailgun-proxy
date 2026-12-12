package mailpit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var namedAddress = regexp.MustCompile(`^\s*(.*?)\s*<([^>]+)>\s*$`)

type Address struct {
	Name  string `json:"Name,omitempty"`
	Email string `json:"Email"`
}

type Attachment struct {
	Filename    string `json:"Filename"`
	ContentType string `json:"ContentType"`
	Content     string `json:"Content"`
}

type Message struct {
	From        Address      `json:"From"`
	To          []Address    `json:"To"`
	Subject     string       `json:"Subject"`
	HTML        string       `json:"HTML"`
	Text        string       `json:"Text"`
	Attachments []Attachment `json:"Attachments,omitempty"`
}

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func ParseAddress(s string) Address {
	if m := namedAddress.FindStringSubmatch(s); m != nil {
		name := strings.TrimSuffix(strings.TrimPrefix(m[1], `"`), `"`)
		return Address{Name: name, Email: m[2]}
	}
	return Address{Email: strings.TrimSpace(s)}
}

func (c *Client) Send(ctx context.Context, m Message) (string, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/send", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return "", fmt.Errorf("mailpit: status %d", res.StatusCode)
	}
	var out struct {
		ID string `json:"ID"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.ID, nil
}
