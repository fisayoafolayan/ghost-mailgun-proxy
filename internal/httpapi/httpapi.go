package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/fisayoafolayan/ghost-mailgun-proxy/internal/payload"
)

const MaxBodyBytes = 25 << 20

type SubmitFunc func(ctx context.Context, domain string, b payload.Batch) (int, any)

type Options struct {
	APIKey string
	Health any
	Submit SubmitFunc
}

func New(opts Options) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v3/{domain}/messages", func(w http.ResponseWriter, r *http.Request) {
		messages(w, r, opts.Submit)
	})
	mux.HandleFunc("GET /v3/{domain}/events", events)
	mux.HandleFunc("GET /v3/{domain}/events/{rest...}", events)
	mux.HandleFunc("/", notFound)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			writeJSON(w, http.StatusOK, opts.Health)
			return
		}
		if !authorized(r, opts.APIKey) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "unauthorized"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func messages(w http.ResponseWriter, r *http.Request, submit SubmitFunc) {
	batch, err := payload.Parse(r.Header.Get("Content-Type"), http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			w.Header().Set("Connection", "close")
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"message": "payload too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}

	status, body := submit(r.Context(), r.PathValue("domain"), batch)
	writeJSON(w, status, body)
}

func events(w http.ResponseWriter, r *http.Request) {
	base := fmt.Sprintf("http://%s/v3/%s/events/start", r.Host, r.PathValue("domain"))
	writeJSON(w, http.StatusOK, map[string]any{
		"items": []any{},
		"paging": map[string]string{
			"first": base, "last": base, "previous": base, "next": base,
		},
	})
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{
		"message": fmt.Sprintf("no route for %s %s", r.Method, r.URL.Path),
	})
}

func authorized(r *http.Request, apiKey string) bool {
	if apiKey == "" {
		return true
	}
	_, password, ok := r.BasicAuth()
	return ok && subtle.ConstantTimeCompare([]byte(password), []byte(apiKey)) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
