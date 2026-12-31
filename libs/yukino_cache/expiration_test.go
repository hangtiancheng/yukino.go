package yukino_cache

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestGroupExpirationBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ttl = 20 * time.Millisecond
		loads := 0
		group := NewGroup(t.Name(), 1024, GetterFunc(func(context.Context, string) ([]byte, error) {
			loads++
			return []byte("reloaded"), nil
		}), WithExpiration(ttl))
		defer group.Close()
		if err := group.Set(t.Context(), "key", []byte("manual")); err != nil {
			t.Fatal(err)
		}
		check := func(want string, wantLoads int) {
			t.Helper()
			got, err := group.Get(t.Context(), "key")
			if err != nil || got.String() != want || loads != wantLoads {
				t.Fatalf("Get = %q, %v with %d loads, want %q with %d loads", got.String(), err, loads, want, wantLoads)
			}
		}
		time.Sleep(ttl - time.Nanosecond)
		check("manual", 0)
		time.Sleep(time.Nanosecond)
		check("reloaded", 1)
		check("reloaded", 1)
	})
}
