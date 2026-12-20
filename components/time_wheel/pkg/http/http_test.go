package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func Test_getCompleteURL(t *testing.T) {
	tests := []struct {
		name   string
		origin string
		params map[string]string
		want   string
	}{
		{"no params", "http://x.com/api", nil, "http://x.com/api"},
		{"empty params", "http://x.com/api", map[string]string{}, "http://x.com/api"},
		{"existing query", "http://x.com/api?a=1#frag", map[string]string{"b": "2"}, "http://x.com/api?a=1&b=2#frag"},
		{"simple params", "http://x.com/api", map[string]string{"a": "1", "b": "2"}, "http://x.com/api?a=1&b=2"},
		{"params needing escaping", "http://x.com/api", map[string]string{"q": "hello world"}, "http://x.com/api?q=hello+world"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getCompleteURL(tt.origin, tt.params); got != tt.want {
				t.Fatalf("getCompleteURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNoContentCallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	if err := NewClient().JSONPost(t.Context(), server.URL, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}
