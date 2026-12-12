package sigv4

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSignMatchesAWSWorkedExample(t *testing.T) {
	u, err := url.Parse("https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08")
	if err != nil {
		t.Fatal(err)
	}
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")

	got := Sign(Request{
		Method:  http.MethodGet,
		URL:     u,
		Header:  header,
		Service: "iam",
		Region:  "us-east-1",
		Time:    time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC),
	}, Credentials{
		AccessKeyID:     "AKIDEXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
	})

	if d := got.Get("X-Amz-Date"); d != "20150830T123600Z" {
		t.Errorf("X-Amz-Date = %q", d)
	}
	auth := got.Get("Authorization")
	if !strings.Contains(auth, "SignedHeaders=content-type;host;x-amz-date,") {
		t.Errorf("SignedHeaders wrong: %q", auth)
	}
	if !strings.HasSuffix(auth, "Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7") {
		t.Errorf("signature wrong: %q", auth)
	}
}

func TestSessionTokenIsSignedAndReturned(t *testing.T) {
	u, _ := url.Parse("https://email.us-east-1.amazonaws.com/v2/email/outbound-emails")
	got := Sign(Request{
		Method:  http.MethodPost,
		URL:     u,
		Header:  http.Header{"Content-Type": {"application/json"}},
		Body:    []byte(`{}`),
		Service: "ses",
		Region:  "us-east-1",
		Time:    time.Now(),
	}, Credentials{AccessKeyID: "AKID", SecretAccessKey: "secret", SessionToken: "token"})

	if got.Get("X-Amz-Security-Token") != "token" {
		t.Errorf("session token not returned")
	}
	if !strings.Contains(got.Get("Authorization"), "x-amz-security-token") {
		t.Errorf("session token not in SignedHeaders: %q", got.Get("Authorization"))
	}
}
