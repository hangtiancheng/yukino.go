package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/protocol"
)

type testCodec struct{}

func (testCodec) Marshal(v any) ([]byte, error) {
	return []byte("unused"), nil
}

func (testCodec) Unmarshal(data []byte, v any) error {
	out := v.(*string)
	*out = "decoded:" + string(data)
	return nil
}

func TestFutureCompletion(t *testing.T) {
	f := NewFuture()
	var callbacks int32
	f.OnComplete(func(err error) {
		if err != nil {
			t.Fatalf("callback error = %v", err)
		}
		atomic.AddInt32(&callbacks, 1)
	})
	f.Done([]byte(`{"Name":"ok","Size":1}`), nil)
	f.Done(nil, errors.New("ignored"))
	if !f.IsDone() {
		t.Fatal("future should be done")
	}
	if atomic.LoadInt32(&callbacks) != 1 {
		t.Fatalf("callbacks = %d, want 1", callbacks)
	}
	data, err := f.Wait()
	if err != nil {
		t.Fatalf("Wait returned error: %v", err)
	}
	if string(data) == "" {
		t.Fatal("expected result data")
	}
	var out struct {
		Name string
		Size int
	}
	if err := f.GetResult(&out); err != nil {
		t.Fatalf("GetResult returned error: %v", err)
	}
	if out.Name != "ok" || out.Size != 1 {
		t.Fatalf("decoded result = %+v", out)
	}
}

func TestFutureUsesConfiguredCodec(t *testing.T) {
	f := NewFutureWithCodec(testCodec{})
	f.Done([]byte("raw"), nil)

	var out string
	if err := f.GetResult(&out); err != nil {
		t.Fatalf("GetResult returned error: %v", err)
	}
	if out != "decoded:raw" {
		t.Fatalf("decoded result = %q", out)
	}
}

func TestFutureTimeoutsAndErrors(t *testing.T) {
	f := NewFuture()
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := f.WaitWithContext(ctx); err == nil {
		t.Fatal("expected WaitWithContext timeout")
	}
	if _, err := f.WaitWithTimeout(time.Millisecond); err == nil {
		t.Fatal("expected WaitWithTimeout timeout")
	}
	if err := f.GetResultWithContext(ctx, &struct{}{}); err == nil {
		t.Fatal("expected GetResultWithContext timeout")
	}
	want := errors.New("failed")
	f.Done(nil, want)
	if _, err := f.Wait(); !errors.Is(err, want) {
		t.Fatalf("Wait error = %v, want %v", err, want)
	}
	if err := f.GetResult(&struct{}{}); !errors.Is(err, want) {
		t.Fatalf("GetResult error = %v, want %v", err, want)
	}
}

func TestTCPConnectionAndPacketBuffer(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	client := NewTCPConnection(clientConn)
	server := NewTCPConnection(serverConn)
	want := &protocol.Message{
		Header: &protocol.Header{RequestID: 9, ServiceName: "S", MethodName: "M"},
		Body:   []byte("body"),
	}
	errCh := make(chan error, 1)
	go func() { errCh <- client.Write(want) }()
	got, err := server.Read()
	if err != nil {
		t.Fatalf("Read returned error: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("Write returned error: %v", err)
	}
	if got.Header.RequestID != want.Header.RequestID || string(got.Body) != "body" {
		t.Fatalf("message = %+v body=%q", got.Header, got.Body)
	}

	encoded, err := protocol.Encode(want)
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	var pb PacketBuffer
	pb.Write(encoded[:5])
	if pkt, err := pb.Read(); err != nil || pkt != nil {
		t.Fatal("partial packet should not be ready")
	}
	pb.Write(encoded[5:])
	if pkt, err := pb.Read(); err != nil || len(pkt) != len(encoded) {
		t.Fatalf("packet len = %d, want %d", len(pkt), len(encoded))
	}
}

func TestTCPClientSendAsync(t *testing.T) {
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}
	defer lis.Close()
	go func() {
		conn, err := lis.Accept()
		if err != nil {
			return
		}
		tc := NewTCPConnection(conn)
		defer tc.Close()
		msg, err := tc.Read()
		if err != nil {
			return
		}
		_ = tc.Write(&protocol.Message{
			Header: &protocol.Header{RequestID: msg.Header.RequestID},
			Body:   []byte(`{"Result":12}`),
		})
	}()
	client, err := newTCPClient(lis.Addr().String())
	if err != nil {
		t.Fatalf("newTCPClient returned error: %v", err)
	}
	defer client.Close()
	future, err := client.SendAsync(&protocol.Message{Header: &protocol.Header{}, Body: []byte("request")})
	if err != nil {
		t.Fatalf("SendAsync returned error: %v", err)
	}
	data, err := future.WaitWithTimeout(time.Second)
	if err != nil {
		t.Fatalf("WaitWithTimeout returned error: %v", err)
	}
	if string(data) != `{"Result":12}` {
		t.Fatalf("data = %q", data)
	}
}

func TestTCPClientCloseAndPool(t *testing.T) {
	if _, err := newTCPClient("127.0.0.1:1"); err == nil {
		t.Fatal("expected dial error")
	}
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}
	defer lis.Close()
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	pool := NewConnectionPool(lis.Addr().String(), 0, 1)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pool.Acquire(cancelled); err == nil {
		t.Fatal("expected canceled context error")
	}
	conn, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire returned error: %v", err)
	}
	if _, err := pool.Acquire(context.Background()); err != nil {
		t.Fatalf("Acquire existing returned error: %v", err)
	}
	_ = conn.Close()
	if _, err := pool.Acquire(context.Background()); err != nil {
		t.Fatalf("Acquire after closed connection returned error: %v", err)
	}
	pool.Close()
	pool.Close()
	if _, err := pool.Acquire(context.Background()); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("Acquire after Close = %v, want ErrPoolClosed", err)
	}
}

func TestTCPClientCloseUnblocksPending(t *testing.T) {
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen returned error: %v", err)
	}
	defer lis.Close()
	go func() {
		conn, err := lis.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 1024)
		for {
			if _, err := conn.Read(buf); err != nil {
				return
			}
		}
	}()
	client, err := newTCPClient(lis.Addr().String())
	if err != nil {
		t.Fatalf("newTCPClient returned error: %v", err)
	}
	future, err := client.SendAsync(&protocol.Message{Header: &protocol.Header{}, Body: []byte("request")})
	if err != nil {
		t.Fatalf("SendAsync returned error: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := future.Wait()
		done <- err
	}()
	_ = client.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected connection closed error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not unblock pending future")
	}
}

func TestClientStreamTerminalNonBlocking(t *testing.T) {
	s := NewClientStreamConn(context.Background(), testCodec{})
	for range 64 {
		s.Push([]byte("frame"))
	}
	terminated := make(chan struct{})
	go func() {
		s.End()
		close(terminated)
	}()
	select {
	case <-terminated:
	case <-time.After(time.Second):
		t.Fatal("End blocked on a full stream buffer")
	}
	for i := range 64 {
		var out string
		if err := s.Recv(&out); err != nil {
			t.Fatalf("Recv[%d] returned error: %v", i, err)
		}
	}
	var out string
	if err := s.Recv(&out); err != io.EOF {
		t.Fatalf("Recv after end = %v, want io.EOF", err)
	}
}

func TestFutureObserversCanWait(t *testing.T) {
	f := NewFuture()
	var called int
	f.OnComplete(func(error) { called++ })
	f.OnComplete(func(error) {
		if !f.IsDone() {
			t.Error("callback cannot wait on its own result")
		}
		called++
	})
	f.Done(nil, nil)
	if called != 2 {
		t.Fatalf("callbacks = %d", called)
	}
}

func TestLocalCompletionReleasesPending(t *testing.T) {
	a, b := net.Pipe()
	client := &TCPClient{conn: NewTCPConnection(a)}
	defer client.Close()
	defer b.Close()
	go io.Copy(io.Discard, b)
	msg := &protocol.Message{Header: &protocol.Header{}}
	f, err := client.SendAsync(msg)
	if err != nil {
		t.Fatal(err)
	}
	f.Done(nil, context.DeadlineExceeded)
	if _, ok := client.pending.Load(msg.Header.RequestID); ok {
		t.Error("timed-out request retained")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := client.SendStream(ctx, msg, testCodec{}); err != nil {
		t.Fatal(err)
	}
	cancel()
	deadline := time.Now().Add(time.Second)
	for {
		if _, ok := client.streams.Load(msg.Header.RequestID); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cancelled stream retained")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestStreamWriteHonorsDeadline(t *testing.T) {
	a, b := net.Pipe()
	client := &TCPClient{conn: NewTCPConnection(a)}
	defer client.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := client.SendStream(ctx, &protocol.Message{Header: &protocol.Header{}}, testCodec{})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("write error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("write blocked beyond deadline")
	}
}

func TestWriteCancellationDoesNotAffectNextRequest(t *testing.T) {
	a, b := net.Pipe()
	client := &TCPClient{conn: NewTCPConnection(a)}
	defer client.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err := client.SendAsyncContext(ctx, &protocol.Message{Header: &protocol.Header{}}, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked unary write = %v", err)
	}
	next, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	go io.Copy(io.Discard, b)
	if _, err := client.SendAsyncContext(next, &protocol.Message{Header: &protocol.Header{}}, nil); err != nil {
		t.Fatalf("reuse after zero-byte timeout: %v", err)
	}
}

func TestPoolWaitHonorsContext(t *testing.T) {
	pool := NewConnectionPool("unused", 0, 1)
	pool.lock <- struct{}{}
	defer func() { <-pool.lock }()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := pool.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire = %v", err)
	}
}

func TestStreamDisconnectBeforeEnd(t *testing.T) {
	local, remote := net.Pipe()
	defer remote.Close()
	client := &TCPClient{conn: NewTCPConnection(local)}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stream := NewClientStreamConn(ctx, testCodec{})
	client.streams.Store(uint64(1), stream)
	go client.readLoop()
	if err := remote.Close(); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := stream.Recv(&out); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("stream lost without an end frame: %v", err)
	}
}

type finalReadConn struct {
	net.Conn
	data []byte
}

func (c *finalReadConn) Read(p []byte) (int, error) {
	n := copy(p, c.data)
	c.data = c.data[n:]
	return n, io.EOF
}

func TestDrainFramesBeforeReadError(t *testing.T) {
	frame, err := protocol.Encode(&protocol.Message{Header: &protocol.Header{RequestID: 42}})
	if err != nil {
		t.Fatal(err)
	}
	local, remote := net.Pipe()
	defer remote.Close()
	conn := NewTCPConnection(&finalReadConn{Conn: local, data: append(frame, frame...)})
	defer conn.Close()
	for range 2 {
		msg, err := conn.Read()
		if err != nil || msg.Header.RequestID != 42 {
			t.Fatalf("lost final response: %v, %v", msg, err)
		}
	}
	if _, err := conn.Read(); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
}
