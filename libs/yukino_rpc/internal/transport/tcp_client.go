package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/protocol"
)

type TCPClient struct {
	conn *TCPConnection
	addr string

	seq atomic.Uint64

	pending sync.Map
	streams sync.Map

	closed atomic.Int32
}

func newTCPClient(addr string) (*TCPClient, error) {
	return dialTCPClient(context.Background(), addr)
}

func dialTCPClient(ctx context.Context, addr string) (*TCPClient, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	c := &TCPClient{
		conn: NewTCPConnection(rawConn),
		addr: addr,
	}

	go c.readLoop()
	return c, nil
}

func (c *TCPClient) nextSeq() uint64 {
	return c.seq.Add(1)
}

func (c *TCPClient) SendAsync(msg *protocol.Message) (*Future, error) {
	return c.SendAsyncWithCodec(msg, nil)
}

func (c *TCPClient) SendAsyncWithCodec(msg *protocol.Message, cc codec.Codec) (*Future, error) {
	return c.SendAsyncContext(context.Background(), msg, cc)
}

func (c *TCPClient) SendAsyncContext(ctx context.Context, msg *protocol.Message, cc codec.Codec) (*Future, error) {
	if c.closed.Load() == 1 {
		return nil, errors.New("connection closed")
	}

	seq := c.nextSeq()
	msg.Header.RequestID = seq

	future := NewFutureWithCodec(cc)
	future.release = func() { c.pending.Delete(seq) }
	c.pending.Store(seq, future)

	if c.closed.Load() == 1 {
		c.pending.Delete(seq)
		return nil, errors.New("connection closed")
	}

	if err := c.write(ctx, msg); err != nil {
		c.pending.Delete(seq)
		return nil, err
	}

	return future, nil
}

func (c *TCPClient) write(ctx context.Context, msg *protocol.Message) error {
	err := c.conn.WriteContext(ctx, msg)
	// A cancelled waiter has not touched the socket. A partial write,
	// however, closes the transport and must fail all pending calls.
	if err != nil && (c.conn.Context().Err() != nil || !errors.Is(err, ctx.Err())) {
		c.fail(err)
	}
	return err
}

func (c *TCPClient) readLoop() {
	for {
		msg, err := c.conn.Read()
		if err != nil {
			// Only StreamEnd signals a complete stream. Socket EOF means
			// every outstanding response was interrupted.
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			c.fail(err)
			return
		}

		seq := msg.Header.RequestID

		if msg.Header.StreamFlag != protocol.StreamNone {
			if v, ok := c.pending.LoadAndDelete(seq); ok {
				v.(*Future).Done(nil, errors.New("rpc: received stream for unary call"))
				continue
			}
		}
		switch msg.Header.StreamFlag {
		case protocol.StreamData:
			if val, ok := c.streams.Load(seq); ok {
				val.(*ClientStreamConn).Push(msg.Body)
			}
		case protocol.StreamEnd:
			if val, ok := c.streams.LoadAndDelete(seq); ok {
				val.(*ClientStreamConn).End()
			}
		case protocol.StreamError:
			if val, ok := c.streams.LoadAndDelete(seq); ok {
				val.(*ClientStreamConn).Error(errors.New(msg.Header.Error))
			}
		default:
			val, ok := c.pending.LoadAndDelete(seq)
			if !ok {
				// Dispatch failures can arrive before the server identifies a stream.
				if v, found := c.streams.LoadAndDelete(seq); found {
					message := msg.Header.Error
					if message == "" {
						message = "rpc: received unary response for stream"
					}
					v.(*ClientStreamConn).Error(errors.New(message))
				}
				continue
			}
			future := val.(*Future)
			if msg.Header.Error != "" {
				future.Done(nil, errors.New(msg.Header.Error))
			} else {
				future.Done(msg.Body, nil)
			}
		}
	}
}

func (c *TCPClient) SendStream(ctx context.Context, msg *protocol.Message, cc codec.Codec) (*ClientStreamConn, error) {
	return c.OpenStream(ctx, ctx, msg, cc)
}

// OpenStream limits setup to sendCtx while keeping the stream bound to ctx.
func (c *TCPClient) OpenStream(ctx, sendCtx context.Context, msg *protocol.Message, cc codec.Codec) (*ClientStreamConn, error) {
	if c.closed.Load() == 1 {
		return nil, errors.New("connection closed")
	}

	seq := c.nextSeq()
	msg.Header.RequestID = seq

	stream := NewClientStreamConn(ctx, cc)
	c.streams.Store(seq, stream)
	context.AfterFunc(stream.Context(), func() { c.streams.Delete(seq) })

	if c.closed.Load() == 1 {
		stream.Cancel()
		c.streams.Delete(seq)
		return nil, errors.New("connection closed")
	}

	if err := c.write(sendCtx, msg); err != nil {
		stream.Cancel()
		c.streams.Delete(seq)
		return nil, err
	}

	return stream, nil
}

func (c *TCPClient) fail(err error) {
	c.shutdown(err)
}

func (c *TCPClient) shutdown(err error) {
	if !c.closed.CompareAndSwap(0, 1) {
		return
	}

	_ = c.conn.Close()

	c.pending.Range(func(key, value any) bool {
		future := value.(*Future)
		future.Done(nil, err)
		c.pending.Delete(key)
		return true
	})

	c.streams.Range(func(key, value any) bool {
		value.(*ClientStreamConn).Error(err)
		c.streams.Delete(key)
		return true
	})
}

func (c *TCPClient) Close() error {
	c.shutdown(errors.New("connection closed"))
	return nil
}
