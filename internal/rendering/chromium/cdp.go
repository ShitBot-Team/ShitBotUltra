package chromium

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	wsStartTimeout   = 20 * time.Second
	maxCDPPayload    = 64 << 20
	devToolsPrefix   = "DevTools listening on "
)

func browserArgs(userDataDir string) []string {
	return []string{
		"--no-first-run",
		"--no-default-browser-check",
		"--headless",
		"--hide-scrollbars",
		"--mute-audio",
		"--disable-background-networking",
		"--enable-features=NetworkService,NetworkServiceInProcess",
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-breakpad",
		"--disable-client-side-phishing-detection",
		"--disable-default-apps",
		"--disable-dev-shm-usage",
		"--disable-extensions",
		"--disable-features=site-per-process,Translate,BlinkGenPropertyTrees",
		"--disable-hang-monitor",
		"--disable-ipc-flooding-protection",
		"--disable-popup-blocking",
		"--disable-prompt-on-repost",
		"--disable-renderer-backgrounding",
		"--disable-sync",
		"--force-color-profile=srgb",
		"--metrics-recording-only",
		"--safebrowsing-disable-auto-update",
		"--enable-automation",
		"--password-store=basic",
		"--use-mock-keychain",
		"--remote-debugging-port=0",
		"--user-data-dir=" + userDataDir,
		"about:blank",
	}
}

type browserProcess struct {
	cmd         *exec.Cmd
	userDataDir string
	waitDone    chan struct{}
	wsURL       string
	closeOnce   sync.Once
}

func startBrowserProcess(ctx context.Context, executable string) (*browserProcess, error) {
	dataDir, err := os.MkdirTemp("", "sbu-chromium-*")
	if err != nil {
		return nil, err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		_ = os.RemoveAll(dataDir)
		return nil, err
	}
	cmd := exec.Command(executable, browserArgs(dataDir)...)
	cmd.Stdout = pw
	cmd.Stderr = pw
	applyPlatformProcessOptions(cmd)
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		_ = os.RemoveAll(dataDir)
		return nil, err
	}
	_ = pw.Close()

	bp := &browserProcess{
		cmd:         cmd,
		userDataDir: dataDir,
		waitDone:    make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(bp.waitDone)
	}()

	type startOut struct {
		wsURL string
		err   error
	}
	outCh := make(chan startOut, 1)
	go func() {
		defer pr.Close()
		wsURL, readErr := readDevToolsURL(pr)
		outCh <- startOut{wsURL: wsURL, err: readErr}
		if readErr == nil {
			_, _ = io.Copy(io.Discard, pr)
		}
	}()

	timer := time.NewTimer(wsStartTimeout)
	defer timer.Stop()
	select {
	case out := <-outCh:
		if out.err != nil {
			bp.Close()
			return nil, out.err
		}
		bp.wsURL = out.wsURL
		return bp, nil
	case <-timer.C:
		bp.Close()
		return nil, errors.New("timed out waiting for Chromium DevTools endpoint")
	case <-ctx.Done():
		bp.Close()
		return nil, ctx.Err()
	}
}

func readDevToolsURL(r io.Reader) (string, error) {
	reader := bufio.NewReader(r)
	var diag bytes.Buffer
	for {
		line, err := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if idx := strings.Index(trimmed, devToolsPrefix); idx >= 0 {
				wsURL := strings.TrimSpace(trimmed[idx+len(devToolsPrefix):])
				if wsURL != "" {
					return wsURL, nil
				}
			}
			if diag.Len() < 4096 {
				diag.WriteString(trimmed)
				diag.WriteByte('\n')
			}
		}
		if err != nil {
			msg := strings.TrimSpace(diag.String())
			if msg == "" {
				return "", fmt.Errorf("chromium exited before exposing DevTools endpoint: %w", err)
			}
			return "", fmt.Errorf("chromium failed to start: %s", msg)
		}
	}
}

func (p *browserProcess) Close() {
	p.closeOnce.Do(func() {
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		select {
		case <-p.waitDone:
		case <-time.After(3 * time.Second):
		}
		if p.userDataDir != "" {
			// Give OS file handles a brief moment to release after exit on Windows.
			time.Sleep(10 * time.Millisecond)
			_ = os.RemoveAll(p.userDataDir)
		}
	})
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string {
	return fmt.Sprintf("cdp error %d: %s", e.Code, e.Message)
}

type cdpOutgoing struct {
	ID        int64  `json:"id"`
	SessionID string `json:"sessionId,omitempty"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
}

type cdpIncoming struct {
	ID        int64           `json:"id"`
	SessionID string          `json:"sessionId"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *cdpError       `json:"error"`
}

type cdpClient struct {
	conn      *websocket.Conn
	nextID    atomic.Int64
	writeMu   sync.Mutex
	mu        sync.Mutex
	pending   map[int64]chan cdpIncoming
	handler   func(sessionID, method string, params json.RawMessage)
	closed    chan struct{}
	closeOnce sync.Once
	closeErr  error
}

func dialCDP(ctx context.Context, wsURL string) (*cdpClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxCDPPayload)
	c := &cdpClient{
		conn:    conn,
		pending: make(map[int64]chan cdpIncoming),
		closed:  make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *cdpClient) SetEventHandler(fn func(sessionID, method string, params json.RawMessage)) {
	c.mu.Lock()
	c.handler = fn
	c.mu.Unlock()
}

func (c *cdpClient) readLoop() {
	defer c.Close()
	for {
		_, data, err := c.conn.Read(context.Background())
		if err != nil {
			c.mu.Lock()
			if c.closeErr == nil {
				c.closeErr = err
			}
			c.mu.Unlock()
			return
		}
		var msg cdpIncoming
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.ID > 0 && msg.Method == "" {
			c.mu.Lock()
			ch := c.pending[msg.ID]
			delete(c.pending, msg.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- msg
			}
			continue
		}
		if msg.Method != "" {
			c.mu.Lock()
			fn := c.handler
			c.mu.Unlock()
			if fn != nil {
				fn(msg.SessionID, msg.Method, msg.Params)
			}
		}
	}
}

func (c *cdpClient) Call(ctx context.Context, sessionID, method string, params, out any) error {
	id := c.nextID.Add(1)
	payload, err := json.Marshal(cdpOutgoing{
		ID:        id,
		SessionID: sessionID,
		Method:    method,
		Params:    params,
	})
	if err != nil {
		return err
	}

	respCh := make(chan cdpIncoming, 1)
	c.mu.Lock()
	select {
	case <-c.closed:
		err := c.closeErr
		c.mu.Unlock()
		if err != nil {
			return err
		}
		return errors.New("cdp connection closed")
	default:
	}
	c.pending[id] = respCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	c.writeMu.Lock()
	writeErr := c.conn.Write(ctx, websocket.MessageText, payload)
	c.writeMu.Unlock()
	if writeErr != nil {
		return writeErr
	}

	select {
	case msg := <-respCh:
		if msg.Error != nil {
			return msg.Error
		}
		if out != nil && len(msg.Result) > 0 {
			return json.Unmarshal(msg.Result, out)
		}
		return nil
	case <-c.closed:
		c.mu.Lock()
		err := c.closeErr
		c.mu.Unlock()
		if err != nil {
			return err
		}
		return errors.New("cdp connection closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *cdpClient) Close() {
	c.closeOnce.Do(func() {
		close(c.closed)
		_ = c.conn.Close(websocket.StatusNormalClosure, "")
	})
}
