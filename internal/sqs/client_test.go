package sqs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/sigv4"
)

func TestReceiveAndDeleteAreSigned(t *testing.T) {
	var mu sync.Mutex
	var targets, bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		targets = append(targets, r.Header.Get("X-Amz-Target"))
		bodies = append(bodies, string(data))
		mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") {
			http.Error(w, "unsigned", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		if r.Header.Get("X-Amz-Target") == "AmazonSQS.ReceiveMessage" {
			_, _ = w.Write([]byte(`{"Messages":[{"MessageId":"m1","ReceiptHandle":"r1","Body":"{}"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := &Client{
		QueueURL:    srv.URL + "/123/events",
		Endpoint:    srv.URL,
		Region:      "eu-north-1",
		Credentials: sigv4.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"},
		HTTP:        srv.Client(),
	}
	msgs, err := c.Receive(context.Background(), 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ReceiptHandle != "r1" {
		t.Fatalf("messages = %+v", msgs)
	}
	if err := c.Delete(context.Background(), msgs[0].ReceiptHandle); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(targets) != 2 || targets[0] != "AmazonSQS.ReceiveMessage" || targets[1] != "AmazonSQS.DeleteMessage" {
		t.Errorf("targets = %v", targets)
	}
	if !strings.Contains(bodies[0], `"WaitTimeSeconds":20`) || !strings.Contains(bodies[0], `"QueueUrl"`) {
		t.Errorf("receive body = %s", bodies[0])
	}
	if !strings.Contains(bodies[1], `"ReceiptHandle":"r1"`) {
		t.Errorf("delete body = %s", bodies[1])
	}
}

func TestFailedCallReturnsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer srv.Close()
	c := &Client{QueueURL: srv.URL + "/q", Endpoint: srv.URL, Region: "eu-north-1", Credentials: sigv4.Credentials{AccessKeyID: "A", SecretAccessKey: "s"}, HTTP: srv.Client()}
	if _, err := c.Receive(context.Background(), 1, 0); err == nil || !strings.Contains(err.Error(), "status 403") {
		t.Errorf("err = %v, want status 403", err)
	}
}
