package transport

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
)

type streamFrame struct {
	body []byte
}

type ClientStreamConn struct {
	ctx    context.Context
	cancel context.CancelFunc
	ch     chan streamFrame
	codec  codec.Codec

	once    sync.Once
	termCh  chan struct{}
	termErr error
}

func NewClientStreamConn(ctx context.Context, cc codec.Codec) *ClientStreamConn {
	ctx, cancel := context.WithCancel(ctx)
	return &ClientStreamConn{
		ctx:    ctx,
		cancel: cancel,
		ch:     make(chan streamFrame, 64),
		codec:  cc,
		termCh: make(chan struct{}),
	}
}

func (s *ClientStreamConn) Push(body []byte) {
	select {
	case s.ch <- streamFrame{body: body}:
	case <-s.ctx.Done():
	case <-s.termCh:
	}
}

func (s *ClientStreamConn) End() {
	s.terminate(io.EOF)
}

func (s *ClientStreamConn) Error(err error) {
	s.terminate(err)
}

func (s *ClientStreamConn) terminate(err error) {
	s.once.Do(func() {
		s.termErr = err
		close(s.termCh)
		s.cancel()
	})
}

func (s *ClientStreamConn) Recv(msg any) error {
	select {
	case frame := <-s.ch:
		return s.codec.Unmarshal(frame.body, msg)
	default:
	}

	select {
	case frame := <-s.ch:
		return s.codec.Unmarshal(frame.body, msg)
	case <-s.ctx.Done():
		// A terminal frame also cancels the child context. Prefer its
		// result and drain any frames already queued before it.
		select {
		case <-s.termCh:
		default:
			return s.ctx.Err()
		}
		select {
		case frame := <-s.ch:
			return s.codec.Unmarshal(frame.body, msg)
		default:
		}
		return s.termErr
	}
}

// Err reports the terminal frame or local cancellation, even if the caller
// stopped receiving before the last frame.
func (s *ClientStreamConn) Err() error {
	select {
	case <-s.termCh:
		return s.termErr
	default:
		return s.ctx.Err()
	}
}

func (s *ClientStreamConn) Context() context.Context {
	return s.ctx
}

func (s *ClientStreamConn) Cancel() {
	s.cancel()
}

var ErrStreamNotFound = errors.New("stream not found")
