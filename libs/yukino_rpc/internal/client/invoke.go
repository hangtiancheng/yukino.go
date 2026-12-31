package client

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/breaker"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/protocol"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/stream"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/transport"
)

func (c *Client) InvokeAsync(ctx context.Context, service string, method string, args any) (*transport.Future, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	future, err := c.invokeAsync(callCtx, service, method, args)
	if err != nil {
		cancel()
		return nil, err
	}
	stop := context.AfterFunc(callCtx, func() { future.Done(nil, callCtx.Err()) })
	future.OnComplete(func(error) {
		stop()
		cancel()
	})
	return future, nil
}

func (c *Client) Invoke(ctx context.Context, service string, method string, args any, reply any) error {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	future, err := c.invokeAsync(callCtx, service, method, args)
	if err != nil {
		return err
	}
	err = future.GetResultWithContext(callCtx, reply)
	if err != nil && callCtx.Err() != nil {
		future.Done(nil, callCtx.Err())
	}
	return err
}

func (c *Client) InvokeStream(ctx context.Context, service string, method string, args any) (stream.ClientStream, error) {
	if !c.limiter.Allow() {
		return nil, errors.New("rate limit exceeded")
	}

	acquireCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	addr, err := c.getAddr(acquireCtx, service)
	if err != nil {
		return nil, err
	}
	body, err := c.codec.Marshal(args)
	if err != nil {
		return nil, err
	}

	br := c.getBreaker(service, addr)

	if !br.Allow() {
		return nil, errors.New("circuit breaker open")
	}

	conn, err := c.getPool(addr).Acquire(acquireCtx)
	if err != nil {
		recordOutcome(br, err)
		return nil, err
	}

	msg := &protocol.Message{
		Header: &protocol.Header{
			ServiceName: service,
			MethodName:  method,
			CodecType:   protocol.CodecType(c.codecType),
			Compression: codec.CompressionGzip,
		},
		Body: body,
	}

	s, err := conn.OpenStream(ctx, acquireCtx, msg, c.codec)
	if err != nil {
		recordOutcome(br, err)
		return nil, err
	}
	return observeStream(s, br), nil
}

func observeStream(s *transport.ClientStreamConn, br *breaker.CircuitBreaker) *observedStream {
	o := &observedStream{inner: s, br: br}
	// A caller can cancel or abandon the stream without another Recv.
	context.AfterFunc(s.Context(), func() { o.record(s.Err()) })
	return o
}

type observedStream struct {
	inner stream.ClientStream
	br    *breaker.CircuitBreaker
	once  sync.Once
}

func (o *observedStream) Recv(msg any) error {
	err := o.inner.Recv(msg)
	o.record(err)
	return err
}

func (o *observedStream) record(err error) {
	if err == nil {
		return
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	o.once.Do(func() { recordOutcome(o.br, err) })
}

func recordOutcome(br *breaker.CircuitBreaker, err error) {
	switch {
	case err == nil:
		br.RecordSuccess()
	case errors.Is(err, context.Canceled):
		br.RecordCancellation()
	default:
		br.RecordFailure()
	}
}

func (o *observedStream) Context() context.Context {
	return o.inner.Context()
}

func (c *Client) invokeAsync(ctx context.Context, service string, method string, args any) (*transport.Future, error) {
	if !c.limiter.Allow() {
		return nil, errors.New("rate limit exceeded")
	}

	addr, err := c.getAddr(ctx, service)
	if err != nil {
		return nil, err
	}
	body, err := c.codec.Marshal(args)
	if err != nil {
		return nil, err
	}

	br := c.getBreaker(service, addr)

	if !br.Allow() {
		return nil, errors.New("circuit breaker open")
	}

	conn, err := c.getPool(addr).Acquire(ctx)
	if err != nil {
		recordOutcome(br, err)
		return nil, err
	}

	req := &protocol.Message{
		Header: &protocol.Header{
			ServiceName: service,
			MethodName:  method,
			CodecType:   protocol.CodecType(c.codecType),
			Compression: codec.CompressionGzip,
		},
		Body: body,
	}
	future, err := conn.SendAsyncContext(ctx, req, c.codec)
	if err != nil {
		recordOutcome(br, err)
		return nil, err
	}

	future.OnComplete(func(err error) { recordOutcome(br, err) })
	return future, nil
}
