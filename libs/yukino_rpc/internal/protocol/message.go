package protocol

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
)

const Magic uint16 = 0x1234

type Message struct {
	Header *Header
	Body   []byte
}

// PacketSize checks both wire fields and the platform slice size before
// narrowing any offsets. Two uint32 lengths may sum to more than 4 GiB.
func PacketSize(headerLen, bodyLen uint64) (int, error) {
	if headerLen > math.MaxUint32 || bodyLen > math.MaxUint32 || 10+headerLen+bodyLen > math.MaxInt {
		return 0, fmt.Errorf("packet too large")
	}
	return int(10 + headerLen + bodyLen), nil
}

func Encode(msg *Message) ([]byte, error) {
	if msg == nil || msg.Header == nil {
		return nil, fmt.Errorf("header is nil")
	}

	bodyBytes := msg.Body

	if msg.Header.Compression != codec.CompressionNone {
		var err error
		bodyBytes, err = codec.Compress(bodyBytes, msg.Header.Compression)
		if err != nil {
			return nil, err
		}
	}

	headerCodec, err := codec.New(codec.JSON)
	if err != nil {
		return nil, err
	}

	headerBytes, err := headerCodec.Marshal(msg.Header)
	if err != nil {
		return nil, err
	}

	total, err := PacketSize(uint64(len(headerBytes)), uint64(len(bodyBytes)))
	if err != nil {
		return nil, err
	}
	buf := make([]byte, total)

	binary.BigEndian.PutUint16(buf[0:2], Magic)

	binary.BigEndian.PutUint32(buf[2:6], uint32(len(headerBytes)))

	binary.BigEndian.PutUint32(buf[6:10], uint32(len(bodyBytes)))

	copy(buf[10:], headerBytes)

	copy(buf[10+len(headerBytes):], bodyBytes)

	return buf, nil
}

func DecodeHeaderLen(data []byte) uint32 {
	if len(data) < 4 {
		return 0
	}
	return binary.BigEndian.Uint32(data)
}

func DecodeBodyLen(data []byte) uint32 {
	if len(data) < 4 {
		return 0
	}
	return binary.BigEndian.Uint32(data)
}

func Decode(data []byte) (*Message, error) {

	if len(data) < 10 {
		return nil, fmt.Errorf("data too short")
	}

	if binary.BigEndian.Uint16(data[0:2]) != Magic {
		return nil, fmt.Errorf("invalid magic number")
	}

	headerLen := binary.BigEndian.Uint32(data[2:6])
	bodyLen := binary.BigEndian.Uint32(data[6:10])

	totalLen, err := PacketSize(uint64(headerLen), uint64(bodyLen))
	if err != nil {
		return nil, err
	}
	if len(data) < totalLen {
		return nil, fmt.Errorf("incomplete packet")
	}

	bodyStart := 10 + int(headerLen)
	headerBytes := data[10:bodyStart]

	headerCodec, err := codec.New(codec.JSON)
	if err != nil {
		return nil, err
	}

	var header Header
	if err := headerCodec.Unmarshal(headerBytes, &header); err != nil {
		return nil, err
	}

	bodyBytes := data[bodyStart:totalLen]

	if header.Compression != codec.CompressionNone {
		bodyBytes, err = codec.Decompress(bodyBytes, header.Compression)
		if err != nil {
			return nil, err
		}
	}

	return &Message{
		Header: &header,
		Body:   bodyBytes,
	}, nil
}
