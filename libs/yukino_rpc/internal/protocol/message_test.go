package protocol

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	msg := &Message{
		Header: &Header{
			RequestID:   42,
			ServiceName: "Arith",
			MethodName:  "Add",
			CodecType:   CodecTypeJSON,
			Compression: codec.CompressionGzip,
		},
		Body: []byte("hello"),
	}
	data, err := Encode(msg)
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	if binary.BigEndian.Uint16(data[:2]) != Magic {
		t.Fatal("encoded magic number mismatch")
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode returned error: %v", err)
	}
	if decoded.Header.RequestID != msg.Header.RequestID || decoded.Header.ServiceName != msg.Header.ServiceName {
		t.Fatalf("decoded header = %+v", decoded.Header)
	}
	if string(decoded.Body) != "hello" {
		t.Fatalf("decoded body = %q", decoded.Body)
	}
}

func TestEncodeDecodeErrors(t *testing.T) {
	if _, err := Encode(&Message{}); err == nil {
		t.Fatal("expected nil header error")
	}
	if got := DecodeHeaderLen([]byte{1}); got != 0 {
		t.Fatalf("short header len = %d, want 0", got)
	}
	if got := DecodeBodyLen([]byte{1}); got != 0 {
		t.Fatalf("short body len = %d, want 0", got)
	}
	if _, err := Decode([]byte{1, 2}); err == nil || !strings.Contains(err.Error(), "too short") {
		t.Fatalf("expected short data error, got %v", err)
	}
	data, err := Encode(&Message{Header: &Header{}, Body: []byte("body")})
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	data[0] = 0
	if _, err := Decode(data); err == nil || !strings.Contains(err.Error(), "magic") {
		t.Fatalf("expected magic error, got %v", err)
	}
	data, err = Encode(&Message{Header: &Header{}, Body: []byte("body")})
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	if _, err := Decode(data[:len(data)-1]); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected incomplete packet error, got %v", err)
	}
	data, err = Encode(&Message{Header: &Header{Compression: codec.CompressionGzip}, Body: []byte("body")})
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	headerLen := binary.BigEndian.Uint32(data[2:6])
	bodyStart := 10 + int(headerLen)
	data[bodyStart] ^= 0xff
	if _, err := Decode(data); err == nil {
		t.Fatal("expected decompression error")
	}
}

func TestPacketSizeChecksWireAndPlatformLimits(t *testing.T) {
	if _, err := PacketSize(1, 1<<32); err == nil {
		t.Fatal("body length exceeds wire field")
	}
	total, err := PacketSize(math.MaxUint32, 1)
	if strconv.IntSize == 32 {
		if err == nil {
			t.Fatal("packet length exceeds int")
		}
	} else if err != nil || uint64(total) != 1<<32+10 {
		t.Fatalf("packet size = %d, %v", total, err)
	}
}
