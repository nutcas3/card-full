package iso8583

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Frame transport: each message carries a 2-byte big-endian length prefix,
// the dominant ISO 8583 TCP framing. Profiles may vary the codec but the
// wire framing is transport-level and constant here.

const maxFrameBytes = 4096

func writeFrame(w io.Writer, payload []byte) error {
	if len(payload) > maxFrameBytes {
		return fmt.Errorf("%w: frame exceeds %d bytes", ErrInvalidMessage, maxFrameBytes)
	}
	frame := make([]byte, 2+len(payload))
	binary.BigEndian.PutUint16(frame, uint16(len(payload)))
	copy(frame[2:], payload)
	_, err := w.Write(frame)
	return err
}

func readFrame(r *bufio.Reader) ([]byte, error) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	length := int(binary.BigEndian.Uint16(header))
	if length < 12 || length > maxFrameBytes {
		return nil, fmt.Errorf("%w: frame length %d outside valid range", ErrMalformed, length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// Handler processes one inbound message and returns the response message.
type Handler func(ctx context.Context, request *Message) (*Message, error)

// Server accepts persistent inbound connections and dispatches each frame
// to the router. Connections are long-lived; each frame is handled
// sequentially per connection, matching how network endpoints behave.
type Server struct {
	profile Profile
	handler Handler
}

func NewServer(profile Profile, handler Handler) *Server {
	return &Server{profile: profile, handler: handler}
}

func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		go s.serveConn(ctx, conn)
	}
}

func (s *Server) serveConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		if ctx.Err() != nil {
			return
		}
		payload, err := readFrame(reader)
		if err != nil {
			return
		}
		request, err := s.profile.Decode(payload)
		if err != nil {
			return // malformed frames drop the connection rather than desynchronizing it
		}
		response, err := s.handler(ctx, request)
		if err != nil || response == nil {
			continue // no response for unmatched or rejected messages; the client times out
		}
		encoded, err := s.profile.Encode(response)
		if err != nil {
			return
		}
		if err := writeFrame(conn, encoded); err != nil {
			return
		}
	}
}

// Client is a persistent outbound connection with STAN-based response
// correlation, reconnect, heartbeat, and timeout classification. One
// in-flight request at a time per connection — the classic sync model.
type Client struct {
	profile   Profile
	address   string
	timeout   time.Duration
	tlsConfig *tls.Config // nil means plaintext — sandbox simulators only
	mu        sync.Mutex
	conn      net.Conn
	reader    *bufio.Reader
}

func NewClient(profile Profile, address string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{profile: profile, address: address, timeout: timeout}
}

func (c *Client) connect() error {
	if c.conn != nil {
		return nil
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	var conn net.Conn
	var err error
	if c.tlsConfig != nil {
		conn, err = tls.DialWithDialer(dialer, "tcp", c.address, c.tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", c.address)
	}
	if err != nil {
		return err
	}
	c.conn = conn
	c.reader = bufio.NewReader(conn)
	return nil
}

func (c *Client) reset() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
	c.conn = nil
	c.reader = nil
}

// Send transmits one request and correlates the response by MTI response
// class and STAN (field 11). Errors are classified: ErrTimeout means the
// response is uncertain and the caller must reverse; transport errors mean
// the request likely never processed.
func (c *Client) Send(ctx context.Context, request *Message) (*Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connect(); err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	encoded, err := c.profile.Encode(request)
	if err != nil {
		return nil, err
	}
	if err := writeFrame(c.conn, encoded); err != nil {
		c.reset()
		return nil, fmt.Errorf("write request: %w", err)
	}
	deadline := time.Now().Add(c.timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = c.conn.SetReadDeadline(deadline)
	for {
		payload, err := readFrame(c.reader)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return nil, fmt.Errorf("%w: no response within %s", ErrTimeout, c.timeout)
			}
			if ctx.Err() != nil {
				return nil, fmt.Errorf("%w: %v", ErrTimeout, ctx.Err())
			}
			c.reset()
			return nil, fmt.Errorf("read response: %w", err)
		}
		response, err := c.profile.Decode(payload)
		if err != nil {
			continue // undecodable frame on the wire; keep waiting within deadline
		}
		if response.Get(11) == request.Get(11) && responseClassMatches(request.MTI, response.MTI) {
			return response, nil
		}
		// uncorrelated frame (e.g. network management): skip
	}
}

func responseClassMatches(requestMTI, responseMTI string) bool {
	if len(requestMTI) != 4 || len(responseMTI) != 4 {
		return false
	}
	// x2xx request expects x3xx response class; 0800 expects 0810.
	return requestMTI[:2] == responseMTI[:2] && responseMTI[2] == requestMTI[2]+1
}

// Heartbeat sends an 0800 echo/network-management message and expects 0810.
func (c *Client) Heartbeat(ctx context.Context, stan string) error {
	request := NewMessage("0800").Set(11, stan).Set(70, "301")
	_, err := c.Send(ctx, request)
	return err
}

// SignOn performs the network logon exchange (0800 with network management
// information code 001); SignOff uses code 002. Networks typically require
// sign-on before traffic and key-exchange flows layered on top.
func (c *Client) SignOn(ctx context.Context, stan string) error {
	request := NewMessage("0800").Set(11, stan).Set(70, "001")
	_, err := c.Send(ctx, request)
	return err
}

func (c *Client) SignOff(ctx context.Context, stan string) error {
	request := NewMessage("0800").Set(11, stan).Set(70, "002")
	_, err := c.Send(ctx, request)
	return err
}

// WithTLS configures mutual TLS for the connection; the config must carry
// the client certificate and the network's CA. Never constructed
// implicitly — certificate material comes from deployment configuration.
func (c *Client) WithTLS(config *tls.Config) *Client {
	c.tlsConfig = config
	return c
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reset()
	return nil
}
