package server

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/codec"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/protocol"
	istream "github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/stream"
	"github.com/hangtiancheng/yukino.go/libs/yukino_rpc/internal/transport"
)

var (
	serverStreamType = reflect.TypeFor[istream.ServerStream]()
	contextType      = reflect.TypeFor[context.Context]()
	errorType        = reflect.TypeFor[error]()
)

type Handler struct {
	codec codec.Codec
}

func NewHandler(s any, opts ...HandleOption) (*Handler, error) {
	h := &Handler{}

	for _, opt := range opts {
		if err := opt(h); err != nil {
			return nil, err
		}
	}

	if h.codec == nil {
		return nil, fmt.Errorf("codec must not be nil")
	}

	return h, nil
}

func (h *Handler) Process(conn *transport.TCPConnection, msg *protocol.Message, server any, streamWg *sync.WaitGroup) {
	reqCodec := h.codec
	if ct := msg.Header.CodecType; ct != 0 {
		cc, err := codec.New(codec.Type(ct))
		if err != nil {
			h.writeError(conn, msg.Header.RequestID, err.Error())
			return
		}
		reqCodec = cc
	}

	result, streaming, err := h.invoke(
		conn.Context(),
		conn,
		msg.Header.RequestID,
		server,
		msg.Header.ServiceName,
		msg.Header.MethodName,
		msg.Body,
		reqCodec,
		streamWg,
	)

	if streaming {
		return
	}

	if err != nil {
		h.writeError(conn, msg.Header.RequestID, err.Error())
		return
	}

	body, err := reqCodec.Marshal(result)
	if err != nil {
		h.writeError(conn, msg.Header.RequestID, err.Error())
		return
	}

	resp := &protocol.Message{
		Header: &protocol.Header{
			RequestID:   msg.Header.RequestID,
			Compression: codec.CompressionGzip,
		},
		Body: body,
	}

	if err := conn.Write(resp); err != nil {
		h.writeError(conn, msg.Header.RequestID, err.Error())
	}
}

func (h *Handler) writeError(conn *transport.TCPConnection, requestID uint64, errMsg string) {
	if len(errMsg) > 8192 {
		errMsg = "RPC error message too long"
	}
	resp := &protocol.Message{
		Header: &protocol.Header{
			RequestID:   requestID,
			Error:       errMsg,
			Compression: codec.CompressionGzip,
		},
	}
	_ = conn.Write(resp)
}

func safeCall(method reflect.Value, args []reflect.Value) (results []reflect.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("handler panic: %v", r)
		}
	}()
	return method.Call(args), nil
}

func (h *Handler) invoke(ctx context.Context, conn *transport.TCPConnection, requestID uint64, service any, serviceName, methodName string, body []byte, cc codec.Codec, streamWg *sync.WaitGroup) (any, bool, error) {
	if service == nil {
		return nil, false, fmt.Errorf("service not found: %s", serviceName)
	}

	serviceValue := reflect.ValueOf(service)
	method := serviceValue.MethodByName(methodName)
	if !method.IsValid() {
		return nil, false, fmt.Errorf("method not found: %s.%s", serviceName, methodName)
	}

	methodType := method.Type()
	numIn := methodType.NumIn()
	numOut := methodType.NumOut()

	if numIn == 2 && numOut == 2 &&
		methodType.In(0).Implements(contextType) &&
		methodType.In(1).Kind() == reflect.Pointer &&
		methodType.Out(0).Kind() == reflect.Pointer &&
		methodType.Out(1).Implements(errorType) {

		req := reflect.New(methodType.In(1).Elem())
		if len(body) > 0 {
			if err := cc.Unmarshal(body, req.Interface()); err != nil {
				return nil, false, err
			}
		}
		results, err := safeCall(method, []reflect.Value{reflect.ValueOf(ctx), req})
		if err != nil {
			return nil, false, err
		}
		if errVal := results[1].Interface(); errVal != nil {
			return nil, false, errVal.(error)
		}
		// Keep the declared pointer type, including for a typed nil reply.
		return results[0].Interface(), false, nil
	}

	if numIn == 2 && numOut == 1 && methodType.Out(0).Implements(errorType) {
		reqType := methodType.In(0)

		if reqType.Kind() != reflect.Pointer {
			return nil, false, fmt.Errorf("unsupported method signature: %s.%s", serviceName, methodName)
		}

		req := reflect.New(reqType.Elem())
		if len(body) > 0 {
			if err := cc.Unmarshal(body, req.Interface()); err != nil {
				return nil, false, err
			}
		}

		secondParam := methodType.In(1)

		if secondParam.Implements(serverStreamType) {
			ss := &serverStream{
				conn:      conn,
				requestID: requestID,
				codec:     cc,
				ctx:       ctx,
			}
			if !reflect.TypeOf(ss).AssignableTo(secondParam) {
				return nil, false, fmt.Errorf("unsupported stream type: %s", secondParam)
			}
			args := []reflect.Value{req, reflect.ValueOf(ss)}
			run := func() {
				results, err := safeCall(method, args)
				if err == nil {
					if errVal := results[0].Interface(); errVal != nil {
						err = errVal.(error)
					}
				}
				if err != nil {
					_ = ss.sendError(err.Error())
				} else {
					_ = ss.end()
				}
			}
			if streamWg != nil {
				streamWg.Go(func() {
					run()
				})
			} else {
				run()
			}
			return nil, true, nil
		}

		if secondParam.Kind() == reflect.Pointer {
			reply := reflect.New(secondParam.Elem())
			results, err := safeCall(method, []reflect.Value{req, reply})
			if err != nil {
				return nil, false, err
			}
			if errVal := results[0].Interface(); errVal != nil {
				return nil, false, errVal.(error)
			}
			return reply.Interface(), false, nil
		}
	}

	return nil, false, fmt.Errorf("unsupported method signature: %s.%s", serviceName, methodName)
}
