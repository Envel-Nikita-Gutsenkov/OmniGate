package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	cdpReadLimit  = 64 << 20
	cdpWriteLimit = 10 * time.Second
)

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// cdpConn is a minimal Chrome DevTools Protocol client over one websocket.
// It supports flattened target sessions (sessionId on each command).
type cdpConn struct {
	ws *websocket.Conn

	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan cdpMessage
	closed  bool

	done      chan struct{}
	closeOnce sync.Once
}

func newCDPConn(ws *websocket.Conn) *cdpConn {
	c := &cdpConn{
		ws:      ws,
		pending: map[int64]chan cdpMessage{},
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *cdpConn) readLoop() {
	defer c.Close()
	c.ws.SetReadLimit(cdpReadLimit)
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		var msg cdpMessage
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.ID == 0 {
			continue // protocol event
		}
		c.mu.Lock()
		ch := c.pending[msg.ID]
		delete(c.pending, msg.ID)
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
		}
	}
}

// Close terminates the websocket and unblocks all pending calls.
func (c *cdpConn) Close() {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		close(c.done)
		_ = c.ws.Close()
	})
}

// callRaw sends one CDP command and returns its raw result.
func (c *cdpConn) callRaw(ctx context.Context, session, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("cdp connection closed")
	}
	c.nextID++
	id := c.nextID
	ch := make(chan cdpMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	removePending := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}

	data, err := json.Marshal(cdpMessage{ID: id, SessionID: session, Method: method, Params: rawParams})
	if err != nil {
		removePending()
		return nil, err
	}
	c.writeMu.Lock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(cdpWriteLimit))
	werr := c.ws.WriteMessage(websocket.TextMessage, data)
	c.writeMu.Unlock()
	if werr != nil {
		removePending()
		c.Close()
		return nil, fmt.Errorf("cdp write %s: %w", method, werr)
	}

	select {
	case <-ctx.Done():
		removePending()
		return nil, ctx.Err()
	case <-c.done:
		removePending()
		return nil, errors.New("cdp connection closed")
	case reply := <-ch:
		if reply.Error != nil {
			return nil, fmt.Errorf("cdp %s: %s", method, reply.Error.Message)
		}
		return reply.Result, nil
	}
}

// Call sends a CDP command and decodes its result into out (when non-nil).
func (c *cdpConn) Call(ctx context.Context, session, method string, params any, out any) error {
	raw, err := c.callRaw(ctx, session, method, params)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("cdp %s: decode result: %w", method, err)
		}
	}
	return nil
}

// dialWS opens a websocket to the given CDP url.
func dialWS(ctx context.Context, wsURL string, timeout time.Duration) (*websocket.Conn, error) {
	d := websocket.Dialer{
		HandshakeTimeout: timeout,
		ReadBufferSize:   4096,
		WriteBufferSize:  4096,
	}
	ws, resp, err := d.DialContext(ctx, wsURL, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return nil, err
	}
	return ws, nil
}
