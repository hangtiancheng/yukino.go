package xhttp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A non-2xx response must surface as an error even when the body is valid
// JSON; otherwise the executor marks failed callbacks as succeeded.
func TestJSONClientNon2xxIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"boom"}`)
	}))
	defer srv.Close()

	client := NewJSONClient()
	var resp map[string]any
	if err := client.Get(context.Background(), srv.URL, nil, nil, &resp); err == nil {
		t.Fatal("Get against a 500 response returned nil error, want status error")
	}
}

func TestJSONClient2xxStillWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	client := NewJSONClient()
	var resp map[string]any
	if err := client.Get(context.Background(), srv.URL, nil, nil, &resp); err != nil {
		t.Fatalf("Get returned err: %v", err)
	}
	if resp["ok"] != true {
		t.Fatalf("resp = %v, want ok=true", resp)
	}
}
