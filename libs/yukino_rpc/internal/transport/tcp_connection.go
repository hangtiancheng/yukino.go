package transport

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"sync"
	"time"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/protocol"
)

const BufferSize = 4096

type PacketBuffer struct {
	buf  []byte
	lock sync.Mutex
}

func (pb *PacketBuffer) Write(data []byte) {
	pb.lock.Lock()
	pb.buf = append(pb.buf, data...)
	pb.lock.Unlock()
}

func (pb *PacketBuffer) Read() ([]byte, error) {
	pb.lock.Lock()
	defer pb.lock.Unlock()

	for len(pb.buf) >= 2 && binary.BigEndian.Uint16(pb.buf[0:2]) != protocol.Magic {
		pb.buf = pb.buf[1:]
	}

	if len(pb.buf) < 10 {
		return nil, nil
	}

	headerLen := uint64(protocol.DecodeHeaderLen(pb.buf[2:6]))
	bodyLen := uint64(protocol.DecodeBodyLen(pb.buf[6:10]))
	totalLen, err := protocol.PacketSize(headerLen, bodyLen)
	if err != nil {
		return nil, err
	}

	if len(pb.buf) < totalLen {
		return nil, nil
	}

	packet := make([]byte, totalLen)
	copy(packet, pb.buf[:totalLen])

	pb.buf = pb.buf[totalLen:]
	return packet, nil
}

type TCPConnection struct {
	conn    net.Conn
	reader  *bufio.Reader
	buffer  *PacketBuffer
	readErr error // report after draining frames returned alongside the error

	writeLock chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
}

func NewTCPConnection(conn net.Conn) *TCPConnection {
	ctx, cancel := context.WithCancel(context.Background())
	return &TCPConnection{
		ctx:       ctx,
		cancel:    cancel,
		writeLock: make(chan struct{}, 1),
		conn:      conn,
		reader:    bufio.NewReaderSize(conn, BufferSize),
		buffer: &PacketBuffer{
			buf: make([]byte, 0, BufferSize*2),
		},
	}
}

func (tc *TCPConnection) Read() (*protocol.Message, error) {
	for {
		packet, err := tc.buffer.Read()
		if err != nil {
			return nil, err
		}
		if packet != nil {
			return protocol.Decode(packet)
		}
		if tc.readErr != nil {
			err := tc.readErr
			tc.readErr = nil
			return nil, err
		}
		tmp := make([]byte, BufferSize)
		n, err := tc.reader.Read(tmp)
		if n > 0 {
			tc.buffer.Write(tmp[:n])
		}
		tc.readErr = err
	}
}

func (tc *TCPConnection) Write(msg *protocol.Message) error {
	return tc.WriteContext(context.Background(), msg)
}

func (tc *TCPConnection) WriteContext(ctx context.Context, msg *protocol.Message) error {
	select {
	case tc.writeLock <- struct{}{}:
		defer func() { <-tc.writeLock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := protocol.Encode(msg)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	// Only the current writer may interrupt its write. Wait for an in-flight
	// cancellation to finish before the next writer can use the socket.
	if ctx.Done() != nil {
		interrupted := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			_ = tc.conn.SetWriteDeadline(time.Now())
			close(interrupted)
		})
		defer func() {
			if !stop() {
				<-interrupted
				_ = tc.conn.SetWriteDeadline(time.Time{})
			}
		}()
	}

	total := 0
	for total < len(data) {
		n, err := tc.conn.Write(data[total:])
		total += n
		if err != nil {
			if total > 0 {
				// The next frame cannot follow a truncated frame.
				_ = tc.Close()
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}

	return nil
}

func (tc *TCPConnection) Context() context.Context { return tc.ctx }

func (tc *TCPConnection) Close() error {
	tc.cancel()
	if tcp, ok := tc.conn.(*net.TCPConn); ok {
		tcp.SetLinger(0)
	}
	return tc.conn.Close()
}

func (tc *TCPConnection) SetReadDeadline(t time.Time) error {
	return tc.conn.SetReadDeadline(t)
}

func (tc *TCPConnection) RemoteAddr() string {
	return tc.conn.RemoteAddr().String()
}
