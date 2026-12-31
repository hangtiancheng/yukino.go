package webserver

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdatePreflight(t *testing.T) {
	s := NewServer(nil, nil, nil)
	req := httptest.NewRequest("OPTIONS", "/api/timer/v1/def", nil)
	req.Header.Set("Access-Control-Request-Method", "PATCH")
	rec := httptest.NewRecorder()
	s.app.ServeHTTP(rec, req)
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "PATCH") {
		t.Fatalf("preflight: %v", rec)
	}
}
