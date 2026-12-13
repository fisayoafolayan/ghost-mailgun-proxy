package eventapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/spool"
)

const maxLimit = 300

var mailgunName = map[string]string{
	"Delivery":  "delivered",
	"Bounce":    "failed",
	"Complaint": "complained",
	"Open":      "opened",
}

func Handler(s *spool.Spool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		limit := maxLimit
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				fail(w, "limit must be a positive integer")
				return
			}
			limit = min(n, maxLimit)
		}

		query := spool.EventQuery{
			Ascending: q.Get("ascending") == "yes",
			Limit:     limit,
		}

		if filter := q.Get("event"); filter != "" {
			query.Kinds = kindsFor(filter)
			if len(query.Kinds) == 0 {
				writePage(w, r, nil)
				return
			}
		}

		if v := q.Get("begin"); v != "" {
			secs, err := strconv.ParseFloat(v, 64)
			if err != nil {
				fail(w, "begin must be a unix timestamp")
				return
			}
			query.Begin = int64(secs * float64(time.Second))
		}
		if v := q.Get("end"); v != "" {
			secs, err := strconv.ParseFloat(v, 64)
			if err != nil {
				fail(w, "end must be a unix timestamp")
				return
			}
			query.End = int64(secs * float64(time.Second))
		}

		if token := r.PathValue("rest"); token != "" {
			ts, id, err := decodeToken(token)
			if err != nil {
				fail(w, "invalid page token")
				return
			}
			query.AfterTS, query.AfterID = ts, id
		}

		rows, err := s.Events(query)
		if err != nil {
			fail(w, "could not read events")
			return
		}
		writePage(w, r, rows)
	}
}

func writePage(w http.ResponseWriter, r *http.Request, rows []spool.EventRow) {
	items := make([]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, mailgunEvent(row))
	}
	body := map[string]any{
		"items":  items,
		"paging": map[string]string{},
	}
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		body["paging"] = map[string]string{
			"next": fmt.Sprintf("%s/v3/%s/events/%s",
				baseURL(r), r.PathValue("domain"), encodeToken(last.OccurredAt, last.ID)),
		}
	}
	writeJSON(w, http.StatusOK, body)
}

func mailgunEvent(row spool.EventRow) map[string]any {
	event := map[string]any{
		"event":     mailgunName[row.Kind],
		"id":        fmt.Sprintf("%d-%s", row.ID, row.MessageID),
		"timestamp": float64(row.OccurredAt) / float64(time.Second),
		"recipient": row.Recipient,
		"message": map[string]any{
			"headers": map[string]string{
				"message-id": row.ProviderID,
				"to":         row.Recipient,
			},
		},
		"user-variables": map[string]string{"email-id": row.EmailID},
	}
	if row.Kind == "Bounce" && row.Severity != "" {
		event["severity"] = row.Severity
	}
	return event
}

func kindsFor(filter string) []string {
	seen := map[string]bool{}
	var kinds []string
	for part := range strings.SplitSeq(filter, " OR ") {
		var kind string
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "delivered":
			kind = "Delivery"
		case "failed":
			kind = "Bounce"
		case "complained":
			kind = "Complaint"
		case "opened":
			kind = "Open"
		default:
			continue
		}
		if !seen[kind] {
			seen[kind] = true
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func baseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		first, _, _ := strings.Cut(proto, ",")
		scheme = strings.TrimSpace(first)
	}
	return scheme + "://" + r.Host
}

func encodeToken(occurredAt, id int64) string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d:%d", occurredAt, id))
}

func decodeToken(token string) (int64, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return 0, 0, err
	}
	left, right, ok := strings.Cut(string(raw), ":")
	if !ok {
		return 0, 0, errors.New("malformed token")
	}
	occurredAt, err := strconv.ParseInt(left, 10, 64)
	if err != nil {
		return 0, 0, err
	}
	id, err := strconv.ParseInt(right, 10, 64)
	if err != nil {
		return 0, 0, err
	}
	return occurredAt, id, nil
}

func fail(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"message": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
