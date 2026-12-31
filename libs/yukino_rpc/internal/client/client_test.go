package client

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/breaker"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/registry"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/transport"
)

func TestNewClientUsesDefaultCodec(t *testing.T) {
	c, err := NewClient(nil)
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	body, err := c.codec.Marshal(map[string]int{"v": 1})
	if err != nil {
		t.Fatalf("default codec Marshal returned error: %v", err)
	}
	if string(body) != `{"v":1}` {
		t.Fatalf("body = %q, want JSON", body)
	}
}

func TestClientOptionValidation(t *testing.T) {
	if _, err := NewClient(nil, WithClientCodec(codec.Type(99))); err == nil {
		t.Fatal("expected invalid codec error")
	}
	if _, err := NewClient(nil, WithClientTimeout(0)); err == nil {
		t.Fatal("expected invalid timeout error")
	}
	if _, err := NewClient(nil, WithClientLoadBalancer(nil)); err == nil {
		t.Fatal("expected nil load balancer error")
	}
}

func TestInvokeAsyncWithoutRegistryReturnsError(t *testing.T) {
	c, err := NewClient(nil)
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	if _, err := c.InvokeAsync(context.Background(), "srv", "Method", &registry.Instance{}); err == nil {
		t.Fatal("expected missing registry error")
	}
}

func TestWithClientTimeoutAcceptsPositiveDuration(t *testing.T) {
	c, err := NewClient(nil, WithClientTimeout(time.Millisecond))
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	if c.timeout != time.Millisecond {
		t.Fatalf("timeout = %s, want %s", c.timeout, time.Millisecond)
	}
}

func TestAbandonedStreamReleasesHalfOpenProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		br := breaker.NewCircuitBreaker(1, 1, time.Second)
		br.RecordFailure()
		time.Sleep(2 * time.Second)
		if !br.Allow() {
			t.Fatal("probe denied")
		}
		s := transport.NewClientStreamConn(t.Context(), nil)
		observeStream(s, br)
		s.Cancel()
		synctest.Wait()
		if !br.Allow() {
			t.Fatal("cancelled probe blocked all subsequent calls")
		}
		next := transport.NewClientStreamConn(t.Context(), nil)
		observeStream(next, br)
		next.End()
		synctest.Wait()
		if br.State() != breaker.Closed {
			t.Fatal("successful probe failed to close circuit")
		}
	})
}

func TestCallerCancellationDoesNotTripBreaker(t *testing.T) {
	br := breaker.NewCircuitBreaker(1, 1, time.Second)
	recordOutcome(br, context.Canceled)
	if !br.Allow() {
		t.Fatal("cancellation opened the circuit")
	}
	recordOutcome(br, context.DeadlineExceeded)
	if br.Allow() {
		t.Fatal("timeout should count as failure")
	}
}
