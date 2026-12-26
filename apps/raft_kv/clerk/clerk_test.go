package clerk

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCloseEndsRetriesAndQueuedWrites(t *testing.T) {
	c, err := NewClerk([]string{"127.0.0.1:0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.writeSlot <- struct{}{}
	result := make(chan error, 2)
	go func() { result <- c.Put(ctx, "key", "value") }()
	go func() { _, err := c.Get(ctx, "key"); result <- err }()
	for range 2 {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		select {
		case err := <-result:
			if !errors.Is(err, ErrClosed) {
				t.Fatalf("got %v", err)
			}
		case <-ctx.Done():
			t.Fatal("close left requests blocked")
		}
	}
}
