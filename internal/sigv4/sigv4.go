package sigv4

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

type Request struct {
	Method  string
	URL     *url.URL
	Header  http.Header
	Body    []byte
	Service string
	Region  string
	Time    time.Time
}

func Sign(r Request, c Credentials) http.Header {
	amzDate := r.Time.UTC().Format("20060102T150405Z")
	dateStamp := amzDate[:8]

	signed := map[string]string{"host": r.URL.Host}
	for name, values := range r.Header {
		signed[strings.ToLower(name)] = strings.Join(values, ",")
	}
	signed["x-amz-date"] = amzDate
	if c.SessionToken != "" {
		signed["x-amz-security-token"] = c.SessionToken
	}

	names := slices.Sorted(maps.Keys(signed))

	var canonicalHeaders strings.Builder
	for _, name := range names {
		fmt.Fprintf(&canonicalHeaders, "%s:%s\n", name, strings.TrimSpace(signed[name]))
	}
	signedHeaders := strings.Join(names, ";")

	canonicalRequest := strings.Join([]string{
		r.Method,
		canonicalURI(r.URL.Path),
		canonicalQuery(r.URL.Query()),
		canonicalHeaders.String(),
		signedHeaders,
		hashHex(r.Body),
	}, "\n")

	scope := dateStamp + "/" + r.Region + "/" + r.Service + "/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hashHex([]byte(canonicalRequest)),
	}, "\n")

	kDate := sum([]byte("AWS4"+c.SecretAccessKey), dateStamp)
	kRegion := sum(kDate, r.Region)
	kService := sum(kRegion, r.Service)
	kSigning := sum(kService, "aws4_request")
	signature := hex.EncodeToString(sum(kSigning, stringToSign))

	out := http.Header{}
	out.Set("X-Amz-Date", amzDate)
	if c.SessionToken != "" {
		out.Set("X-Amz-Security-Token", c.SessionToken)
	}
	out.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.AccessKeyID, scope, signedHeaders, signature,
	))
	return out
}

func canonicalURI(path string) string {
	if path == "" {
		return "/"
	}
	var segments []string
	for s := range strings.SplitSeq(path, "/") {
		segments = append(segments, encode(s))
	}
	return strings.Join(segments, "/")
}

func canonicalQuery(q url.Values) string {
	type pair struct{ k, v string }
	var pairs []pair
	for k, values := range q {
		for _, v := range values {
			pairs = append(pairs, pair{encode(k), encode(v)})
		}
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		if c := strings.Compare(a.k, b.k); c != 0 {
			return c
		}
		return strings.Compare(a.v, b.v)
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.k + "=" + p.v
	}
	return strings.Join(parts, "&")
}

func encode(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if isUnreserved(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

func hashHex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func sum(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}
