package payload

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"regexp"
	"strings"
)

var ErrNotMultipart = errors.New("expected multipart/form-data")

var (
	placeholder = regexp.MustCompile(`(?i)%recipient\.([a-z0-9_-]+)%`)
	tagToken    = regexp.MustCompile(`(?i)<\s*%tag_[a-z0-9_-]*%\s*>`)
	anyToken    = regexp.MustCompile(`(?i)%[a-z_][a-z0-9_.-]*%`)
	trailComma  = regexp.MustCompile(`\s*,\s*$`)
	doubleComma = regexp.MustCompile(`,\s*,`)
)

type Attachment struct {
	Filename    string
	ContentType string
	Content     []byte
}

type Batch struct {
	From        string
	Recipients  []string
	Subject     string
	HTML        string
	Text        string
	Headers     map[string]string
	Vars        map[string]map[string]string
	Attachments []Attachment
	EmailID     string
}

type Message struct {
	From        string
	To          string
	Subject     string
	HTML        string
	Text        string
	ReplyTo     string
	MessageID   string
	Headers     map[string]string
	Attachments []Attachment
}

type part struct {
	name        string
	filename    string
	contentType string
	value       []byte
}

var multiValued = map[string]bool{
	"to": true, "cc": true, "bcc": true, "attachment": true, "inline": true,
}

func Parse(contentType string, body io.Reader) (Batch, error) {
	mediatype, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediatype != "multipart/form-data" || params["boundary"] == "" {
		return Batch{}, ErrNotMultipart
	}

	parts, err := readParts(multipart.NewReader(body, params["boundary"]))
	if err != nil {
		return Batch{}, err
	}

	fields := map[string][]part{}
	for _, p := range parts {
		fields[p.name] = append(fields[p.name], p)
	}

	b := Batch{
		From:    last(fields, "from"),
		Subject: last(fields, "subject"),
		HTML:    last(fields, "html"),
		Text:    last(fields, "text"),
		Headers: map[string]string{},
		Vars:    map[string]map[string]string{},
	}

	for _, p := range fields["to"] {
		b.Recipients = append(b.Recipients, string(p.value))
	}

	for _, p := range fields["attachment"] {
		if p.filename == "" {
			continue
		}
		b.Attachments = append(b.Attachments, Attachment{
			Filename:    p.filename,
			ContentType: p.contentType,
			Content:     p.value,
		})
	}

	for name := range fields {
		header, ok := strings.CutPrefix(name, "h:")
		if !ok || multiValued[name] {
			continue
		}
		b.Headers[header] = last(fields, name)
	}

	if raw := last(fields, "recipient-variables"); raw != "" {
		vars, err := parseRecipientVariables(raw)
		if err != nil {
			return Batch{}, fmt.Errorf("recipient-variables: %w", err)
		}
		b.Vars = vars
	}

	b.EmailID = strings.TrimSpace(last(fields, "v:email-id"))

	return b, nil
}

func readParts(mr *multipart.Reader) ([]part, error) {
	var parts []part
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		value, err := io.ReadAll(p)
		if err != nil {
			return nil, err
		}
		if p.FormName() == "" {
			continue
		}
		ct := p.Header.Get("Content-Type")
		if ct == "" {
			ct = "text/plain"
		}
		parts = append(parts, part{
			name:        p.FormName(),
			filename:    p.FileName(),
			contentType: ct,
			value:       value,
		})
	}
}

func last(fields map[string][]part, name string) string {
	ps := fields[name]
	if len(ps) == 0 {
		return ""
	}
	return string(ps[len(ps)-1].value)
}

func parseRecipientVariables(raw string) (map[string]map[string]string, error) {
	var parsed map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]string, len(parsed))
	for addr, values := range parsed {
		vars := make(map[string]string, len(values))
		for key, v := range values {
			if s, ok := scalar(v); ok {
				vars[key] = s
			}
		}
		out[addr] = vars
	}
	return out, nil
}

func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case float64, bool:
		return fmt.Sprint(x), true
	default:
		return "", false
	}
}

func expand(text string, vars map[string]string) string {
	if text == "" || len(vars) == 0 {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(m string) string {
		key := placeholder.FindStringSubmatch(m)[1]
		if v, ok := vars[key]; ok {
			return v
		}
		return m
	})
}

func headerValue(raw string, vars map[string]string) string {
	v := expand(raw, vars)
	v = tagToken.ReplaceAllString(v, "")
	v = anyToken.ReplaceAllString(v, "")
	v = trailComma.ReplaceAllString(v, "")
	v = doubleComma.ReplaceAllString(v, ",")
	return strings.TrimSpace(v)
}

func (b Batch) Message(recipient string) Message {
	vars := b.Vars[recipient]
	m := Message{
		From:        b.From,
		To:          recipient,
		Subject:     expand(b.Subject, vars),
		HTML:        expand(b.HTML, vars),
		Text:        expand(b.Text, vars),
		Headers:     map[string]string{},
		Attachments: b.Attachments,
	}
	for name, raw := range b.Headers {
		v := headerValue(raw, vars)
		if v == "" {
			continue
		}
		switch strings.ToLower(name) {
		case "reply-to":
			m.ReplyTo = v
		case "message-id":
			m.MessageID = strings.Trim(v, "<>")
		default:
			m.Headers[name] = v
		}
	}
	return m
}
