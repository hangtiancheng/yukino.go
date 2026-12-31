package rpc

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/wrapperspb"
)

type fixService struct{}

func (s *fixService) Echo(ctx context.Context, req *streamRequest) (*unaryReply, error) {
	return &unaryReply{Value: req.Count}, nil
}

func (s *fixService) Panic(ctx context.Context, req *streamRequest) (*unaryReply, error) {
	panic("boom")
}

func (s *fixService) BadReturn(ctx context.Context, req *streamRequest) (int, error) {
	return 0, nil
}

func (s *fixService) SlowStream(req *streamRequest, stream ServerStream) error {
	for i := 0; i < req.Count; i++ {
		time.Sleep(50 * time.Millisecond)
		if err := stream.Send(&streamChunk{Index: i}); err != nil {
			return err
		}
	}
	return nil
}

func startFixServer(t *testing.T) (string, *Server) {
	t.Helper()
	server := NewServer()
	server.Register("Fix", &fixService{})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	go server.Serve(lis)
	return lis.Addr().String(), server
}

func TestGracefulStopWithIdleConnection(t *testing.T) {
	addr, server := startFixServer(t)

	client, err := Dial(addr, WithTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	var reply unaryReply
	if err := client.Invoke(context.Background(), "Fix", "Echo", &streamRequest{Count: 3}, &reply); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	done := make(chan struct{})
	go func() {
		server.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("GracefulStop did not return with an idle client connection")
	}
}

func TestStreamDoesNotBlockUnary(t *testing.T) {
	addr, server := startFixServer(t)
	defer server.Stop()

	client, err := Dial(addr, WithTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	stream, err := client.NewStream(context.Background(), "Fix", "SlowStream", &streamRequest{Count: 20})
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	_ = stream

	start := time.Now()
	var reply unaryReply
	if err := client.Invoke(context.Background(), "Fix", "Echo", &streamRequest{Count: 1}, &reply); err != nil {
		t.Fatalf("Invoke while streaming: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("unary call was blocked behind the stream for %s", elapsed)
	}
}

func TestPanicAndBadSignatureDoNotCrashServer(t *testing.T) {
	addr, server := startFixServer(t)
	defer server.Stop()

	client, err := Dial(addr, WithTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	var reply unaryReply
	err = client.Invoke(context.Background(), "Fix", "Panic", &streamRequest{}, &reply)
	if err == nil || !strings.Contains(err.Error(), "handler panic") {
		t.Fatalf("Panic invoke error = %v, want handler panic", err)
	}

	err = client.Invoke(context.Background(), "Fix", "BadReturn", &streamRequest{}, &reply)
	if err == nil || !strings.Contains(err.Error(), "unsupported method signature") {
		t.Fatalf("BadReturn invoke error = %v, want unsupported signature", err)
	}

	if err := client.Invoke(context.Background(), "Fix", "Echo", &streamRequest{Count: 9}, &reply); err != nil {
		t.Fatalf("Invoke after panic: %v", err)
	}
	if reply.Value != 9 {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestInvokeAsyncStatic(t *testing.T) {
	addr, server := startFixServer(t)
	defer server.Stop()

	client, err := Dial(addr, WithTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()

	future, err := client.InvokeAsync(context.Background(), "Fix", "Echo", &streamRequest{Count: 5})
	if err != nil {
		t.Fatalf("InvokeAsync: %v", err)
	}
	var reply unaryReply
	if err := future.GetResultWithContext(context.Background(), &reply); err != nil {
		t.Fatalf("GetResultWithContext: %v", err)
	}
	if reply.Value != 5 {
		t.Fatalf("reply = %+v", reply)
	}
}

func (*fixService) ProtoEcho(_ context.Context, in *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	return in, nil
}

func (*fixService) ProtoCopy(in, out *wrapperspb.StringValue) error {
	out.Value = in.Value
	return nil
}

func TestUnaryProtoReplies(t *testing.T) {
	addr, s := startFixServer(t)
	defer s.Stop()
	c, err := Dial(addr, WithDialCodec(CodecProto))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, method := range []string{"ProtoEcho", "ProtoCopy"} {
		var out wrapperspb.StringValue
		if err := c.Invoke(t.Context(), "Fix", method, wrapperspb.String("hello"), &out); err != nil || out.Value != "hello" {
			t.Errorf("%s = %q, %v", method, out.Value, err)
		}
	}
}

func TestStreamDispatchFailure(t *testing.T) {
	addr, s := startFixServer(t)
	defer s.Stop()
	c, err := Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stream, err := c.NewStream(ctx, "Fix", "Missing", &streamRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Recv(&streamChunk{}); err == nil || !strings.Contains(err.Error(), "method not found") {
		t.Fatalf("Recv = %v", err)
	}
}

func TestInvokeAsyncCancellationAfterSend(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	c, err := Dial(lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f, err := c.InvokeAsync(ctx, "Fix", "Echo", &streamRequest{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := f.WaitWithTimeout(time.Second); err != context.Canceled {
		t.Fatalf("future error = %v", err)
	}
}

type waitingService struct {
	started chan struct{}
	done    chan struct{}
	stop    chan struct{}
}

func (s *waitingService) Wait(req *streamRequest, stream ServerStream) error {
	close(s.started)
	select {
	case <-stream.Context().Done():
		close(s.done)
	case <-s.stop:
	}
	return nil
}

func TestStreamContextCanceledOnDisconnect(t *testing.T) {
	addr, s := startFixServer(t)
	defer s.Stop()
	service := &waitingService{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	defer close(service.stop)
	s.Register("Waiting", service)
	c, err := Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.NewStream(t.Context(), "Waiting", "Wait", &streamRequest{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-service.started:
	case <-time.After(time.Second):
		t.Fatal("stream did not start")
	}
	c.Close()
	select {
	case <-service.done:
	case <-time.After(time.Second):
		t.Fatal("server stream context still active after client disconnect")
	}
}

func TestDialRejectsInvalidTimeout(t *testing.T) {
	if c, err := Dial("localhost:1", WithTimeout(0)); err == nil {
		c.Close()
		t.Fatal("zero timeout accepted")
	}
}
