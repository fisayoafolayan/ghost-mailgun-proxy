package sqs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sigv4"
)

type Message struct {
	ID            string `json:"MessageId"`
	ReceiptHandle string `json:"ReceiptHandle"`
	Body          string `json:"Body"`
}

type Client struct {
	QueueURL    string
	Endpoint    string
	Region      string
	Credentials sigv4.Credentials
	HTTP        *http.Client
	Now         func() time.Time
}

func (c *Client) Receive(ctx context.Context, max, waitSeconds int) ([]Message, error) {
	var out struct {
		Messages []Message `json:"Messages"`
	}
	err := c.call(ctx, "ReceiveMessage", map[string]any{
		"QueueUrl":            c.QueueURL,
		"MaxNumberOfMessages": max,
		"WaitTimeSeconds":     waitSeconds,
	}, &out)
	return out.Messages, err
}

func (c *Client) Delete(ctx context.Context, receiptHandle string) error {
	return c.call(ctx, "DeleteMessage", map[string]any{
		"QueueUrl":      c.QueueURL,
		"ReceiptHandle": receiptHandle,
	}, nil)
}

func (c *Client) call(ctx context.Context, action string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	u, err := url.Parse(c.Endpoint + "/")
	if err != nil {
		return err
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	header := http.Header{}
	header.Set("Content-Type", "application/x-amz-json-1.0")
	header.Set("X-Amz-Target", "AmazonSQS."+action)
	signed := sigv4.Sign(sigv4.Request{
		Method:  http.MethodPost,
		URL:     u,
		Header:  header,
		Body:    body,
		Service: "sqs",
		Region:  c.Region,
		Time:    now(),
	}, c.Credentials)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header = header
	for name, values := range signed {
		req.Header[name] = values
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("sqs %s: status %d: %s", action, res.StatusCode, detail)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
