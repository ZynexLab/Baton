package adapters

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type RPCMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	msg := e.Message
	if len(e.Data) > 0 {
		var d map[string]any
		if json.Unmarshal(e.Data, &d) == nil {
			if details, ok := d["details"].(string); ok && details != "" {
				msg += " " + details
			}
		}
	}
	if len(msg) > 1500 {
		msg = msg[:1500]
	}
	return msg
}

type EventHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)

type RPCClient struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	versioned bool
	serial    atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan RPCMessage

	onEvent EventHandler
	closed  chan struct{}
}

func StartRPC(command []string, env []string, cwd string, versioned bool, onEvent EventHandler) (*RPCClient, error) {
	if len(command) == 0 {
		return nil, errors.New("empty command")
	}
	cmd := exec.Command(command[0], command[1:]...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	configureHiddenProc(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start %s: %w", command[0], err)
	}

	c := &RPCClient{
		cmd:       cmd,
		stdin:     stdin,
		versioned: versioned,
		pending:   make(map[string]chan RPCMessage),
		onEvent:   onEvent,
		closed:    make(chan struct{}),
	}
	go c.readLoop(stdout)
	return c, nil
}

func (c *RPCClient) readLoop(r io.Reader) {
	defer close(c.closed)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg RPCMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Method != "" {
			// Server-initiated notification or request (e.g. session/update or session/request_permission)
			go c.handleIncoming(msg)
			continue
		}
		if len(msg.ID) > 0 {
			key := normalizeID(msg.ID)
			c.pendingMu.Lock()
			ch, ok := c.pending[key]
			if ok {
				delete(c.pending, key)
			}
			c.pendingMu.Unlock()
			if ok {
				ch <- msg
			}
		}
	}
	// Fail any pending calls
	c.pendingMu.Lock()
	for k, ch := range c.pending {
		close(ch)
		delete(c.pending, k)
	}
	c.pendingMu.Unlock()
}

func normalizeID(raw json.RawMessage) string {
	var i int64
	if json.Unmarshal(raw, &i) == nil {
		return strconv.FormatInt(i, 10)
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func (c *RPCClient) handleIncoming(msg RPCMessage) {
	if c.onEvent == nil {
		if len(msg.ID) > 0 {
			_ = c.sendRaw(map[string]any{
				"id":    msg.ID,
				"error": map[string]any{"code": -32601, "message": "Unsupported client method"},
			})
		}
		return
	}
	res, err := c.onEvent(context.Background(), msg.Method, msg.Params)
	if len(msg.ID) == 0 {
		return
	}
	if err != nil {
		_ = c.sendRaw(map[string]any{
			"id":    msg.ID,
			"error": map[string]any{"code": -32800, "message": err.Error()},
		})
		return
	}
	if res == nil {
		_ = c.sendRaw(map[string]any{
			"id":    msg.ID,
			"error": map[string]any{"code": -32601, "message": "Unsupported client method"},
		})
		return
	}
	_ = c.sendRaw(map[string]any{
		"id":     msg.ID,
		"result": res,
	})
}

func (c *RPCClient) sendRaw(payload map[string]any) error {
	if c.versioned {
		payload["jsonrpc"] = "2.0"
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(raw)
	return err
}

func (c *RPCClient) Notify(method string, params any) error {
	p := map[string]any{"method": method}
	if params != nil {
		p["params"] = params
	}
	return c.sendRaw(p)
}

func (c *RPCClient) Request(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	id := c.serial.Add(1)
	key := strconv.FormatInt(id, 10)
	ch := make(chan RPCMessage, 1)

	c.pendingMu.Lock()
	c.pending[key] = ch
	c.pendingMu.Unlock()

	err := c.sendRaw(map[string]any{
		"id":     id,
		"method": method,
		"params": params,
	})
	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("agent disconnected: %w", err)
	}

	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer:
		return nil, errors.New("agent request timed out; check installation and login status")
	case msg, ok := <-ch:
		if !ok {
			return nil, errors.New("agent closed the connection unexpectedly")
		}
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	}
}

func (c *RPCClient) Closed() <-chan struct{} {
	return c.closed
}

func (c *RPCClient) Close() error {
	_ = c.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()

	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		if runtime.GOOS == "windows" && c.cmd.Process != nil {
			kill := exec.Command("taskkill.exe", "/PID", strconv.Itoa(c.cmd.Process.Pid), "/T", "/F")
			configureHiddenProc(kill)
			_ = kill.Run()
		} else if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-done
		return nil
	}
}
