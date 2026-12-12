package ses

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sigv4"
)

type Config struct {
	Region           string
	Endpoint         string
	ConfigurationSet string
	Credentials      sigv4.Credentials
}

type Client struct {
	cfg  Config
	http *http.Client
	now  func() time.Time
}

func NewClient(cfg Config) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: 30 * time.Second}, now: time.Now}
}

type SendError struct {
	Status int
}

func (e *SendError) Error() string {
	return fmt.Sprintf("SES status %d", e.Status)
}

func (e *SendError) Retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

type sendRequest struct {
	FromEmailAddress     string      `json:"FromEmailAddress"`
	Destination          destination `json:"Destination"`
	Content              content     `json:"Content"`
	ConfigurationSetName string      `json:"ConfigurationSetName,omitempty"`
}

type destination struct {
	ToAddresses []string `json:"ToAddresses"`
}

type content struct {
	Raw raw `json:"Raw"`
}

type raw struct {
	Data string `json:"Data"`
}

func (c *Client) SendRaw(ctx context.Context, from, to string, message []byte) (string, error) {
	body, err := json.Marshal(sendRequest{
		FromEmailAddress:     from,
		Destination:          destination{ToAddresses: []string{to}},
		Content:              content{Raw: raw{Data: base64.StdEncoding.EncodeToString(message)}},
		ConfigurationSetName: c.cfg.ConfigurationSet,
	})
	if err != nil {
		return "", err
	}

	endpoint, err := url.Parse(c.cfg.Endpoint + "/v2/email/outbound-emails")
	if err != nil {
		return "", err
	}

	header := http.Header{}
	header.Set("Content-Type", "application/json")
	signed := sigv4.Sign(sigv4.Request{
		Method:  http.MethodPost,
		URL:     endpoint,
		Header:  header,
		Body:    body,
		Service: "ses",
		Region:  c.cfg.Region,
		Time:    c.now(),
	}, c.cfg.Credentials)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header = header
	for name, values := range signed {
		req.Header[name] = values
	}

	res, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	if res.StatusCode/100 != 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return "", &SendError{Status: res.StatusCode}
	}

	var out struct {
		MessageID string `json:"MessageId"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out.MessageID, nil
}
