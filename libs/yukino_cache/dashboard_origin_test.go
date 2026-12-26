package yukino_cache

import (
	"net/http/httptest"
	"testing"
)

func TestDashboardOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin string
		allow  bool
	}{
		{"", true}, {"https://CACHE.test:8443", true}, {"http://cache.test:8443", false}, {"https://other.test:8443", false}, {"null", false},
	} {
		r := httptest.NewRequest("GET", "https://cache.test:8443/dashboard/ws", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if dashboardOriginAllowed(r) != tc.allow {
			t.Errorf("unexpected decision for %q", tc.origin)
		}
	}
}
