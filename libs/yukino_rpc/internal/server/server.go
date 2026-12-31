package server

import (
	"errors"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/limiter"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/protocol"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/transport"
)

type Server struct {
	services map[string]any
	limiter  *limiter.TokenBucket
	listener net.Listener
	handler  *Handler

	conns        map[*transport.TCPConnection]struct{}
	closing      chan struct{}
	mu           sync.Mutex
	wg           sync.WaitGroup
	serveWg      sync.WaitGroup
	shutdownOnce sync.Once
}

func NewServer(opts ...ServerOption) (*Server, error) {
	h, err := NewHandler(nil, WithHandlerCodec(codec.JSON))
	if err != nil {
		return nil, err
	}

	s := &Server{
		services: make(map[string]any),
		handler:  h,
		conns:    make(map[*transport.TCPConnection]struct{}),
		closing:  make(chan struct{}),
	}

	for _, opt := range opts {
		if err := opt(s); err != nil {
			return nil, err
		}
	}
	s.limiter = limiter.NewTokenBucket(10000)
	return s, nil
}

func (s *Server) Register(name string, service any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.services[name] = service
}

func (s *Server) Handle(conn *transport.TCPConnection) {
	var streamWg sync.WaitGroup
	defer conn.Close()
	defer streamWg.Wait()

	for {
		msg, err := conn.Read()
		if err != nil {
			// GracefulStop interrupts reads while letting active streams drain.
			// A disconnect must wake handlers waiting on the connection context.
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				_ = conn.Close()
			}
			return
		}

		if !s.limiter.Allow() {
			resp := &protocol.Message{
				Header: &protocol.Header{
					RequestID:   msg.Header.RequestID,
					Error:       "rate limit exceeded",
					Compression: codec.CompressionGzip,
				},
			}
			_ = conn.Write(resp)
			continue
		}
		s.mu.Lock()
		service := s.services[msg.Header.ServiceName]
		s.mu.Unlock()
		s.handler.Process(conn, msg, service, &streamWg)
	}
}

func (s *Server) Serve(lis net.Listener) error {
	s.mu.Lock()
	s.listener = lis

	select {
	case <-s.closing:
		s.mu.Unlock()
		_ = lis.Close()
		return nil
	default:
	}

	s.serveWg.Add(1)
	s.mu.Unlock()
	defer s.serveWg.Done()

	for {
		conn, err := lis.Accept()
		if err != nil {
			select {
			case <-s.closing:
				return nil
			default:
				return err
			}
		}

		tcpConn := transport.NewTCPConnection(conn)

		s.mu.Lock()
		s.conns[tcpConn] = struct{}{}
		s.mu.Unlock()

		s.wg.Go(func() {
			s.Handle(tcpConn)
			s.mu.Lock()
			delete(s.conns, tcpConn)
			s.mu.Unlock()
		})
	}
}

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return ""
}

func (s *Server) GracefulStop() {
	s.beginShutdown()

	s.serveWg.Wait()

	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.SetReadDeadline(time.Now())
	}
	s.mu.Unlock()

	s.wg.Wait()
	s.limiter.Stop()

	log.Println("server graceful stop complete")
}

func (s *Server) Stop() {
	s.beginShutdown()

	s.serveWg.Wait()

	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.limiter.Stop()

	log.Println("server stop complete")
}

func (s *Server) beginShutdown() {
	s.shutdownOnce.Do(func() {
		close(s.closing)

		s.mu.Lock()
		if s.listener != nil {
			_ = s.listener.Close()
		}
		s.mu.Unlock()
	})
}
