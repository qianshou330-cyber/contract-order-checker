package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// TargetInfo represents an entry from Chrome's /json/list debugging endpoint.
type TargetInfo struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// ExecutionContext represents a JS execution context in a frame or iframe.
type ExecutionContext struct {
	ID        int
	FrameID   string
	IsDefault bool
	Origin    string
	Name      string
}

type rpcRequest struct {
	ID     int64       `json:"id"`
	Method string      `json:"method"`
	Params interface{} `json:"params,omitempty"`
}

type rpcMessage struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("cdp error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	Result json.RawMessage
	Err    error
}

// Client manages a CDP WebSocket connection and tracks frame execution contexts.
type Client struct {
	ws         *wsConn
	nextID     atomic.Int64
	pendingMu  sync.Mutex
	pending    map[int64]chan rpcResponse
	ctxMu      sync.RWMutex
	contexts   map[int]ExecutionContext
	topFrameID string
	closedCh   chan struct{}
	closeOnce  sync.Once

	dlMu        sync.Mutex
	dlStarted   bool
	dlCompleted bool
	dlCanceled  bool
	dlFilename  string
}

// ListTargets fetches debuggable targets from Chrome's DevTools HTTP endpoint.
func ListTargets(debugPort int) ([]TargetInfo, error) {
	httpClient := &http.Client{Timeout: 3 * time.Second}
	resp, err := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", debugPort))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var targets []TargetInfo
	if err := json.Unmarshal(body, &targets); err != nil {
		return nil, fmt.Errorf("parse /json/list: %w", err)
	}
	return targets, nil
}

// WaitForPageTarget polls Chrome's debugging port until a suitable page target appears.
func WaitForPageTarget(ctx context.Context, debugPort int, preferURLSubstr string) (TargetInfo, error) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	for {
		targets, err := ListTargets(debugPort)
		if err == nil && len(targets) > 0 {
			var fallback *TargetInfo
			for i := range targets {
				t := targets[i]
				if t.Type != "page" || t.WebSocketDebuggerURL == "" {
					continue
				}
				if strings.HasPrefix(t.URL, "devtools://") || strings.HasPrefix(t.URL, "chrome-extension://") {
					continue
				}
				if preferURLSubstr != "" && strings.Contains(t.URL, preferURLSubstr) {
					return t, nil
				}
				if fallback == nil {
					cp := t
					fallback = &cp
				}
			}
			if fallback != nil {
				return *fallback, nil
			}
		}

		select {
		case <-ctx.Done():
			return TargetInfo{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// Connect establishes a CDP session to the given page WebSocket URL and enables Page + Runtime domains.
func Connect(ctx context.Context, wsURL string) (*Client, error) {
	ws, err := dialWebSocket(wsURL, 10*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Client{
		ws:       ws,
		pending:  make(map[int64]chan rpcResponse),
		contexts: make(map[int]ExecutionContext),
		closedCh: make(chan struct{}),
	}
	go c.readLoop()

	if _, err := c.Call(ctx, "Page.enable", nil); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("Page.enable: %w", err)
	}
	if _, err := c.Call(ctx, "Runtime.enable", nil); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("Runtime.enable: %w", err)
	}
	c.refreshTopFrameID(ctx)
	return c, nil
}

func (c *Client) refreshTopFrameID(ctx context.Context) {
	raw, err := c.Call(ctx, "Page.getFrameTree", nil)
	if err != nil {
		return
	}
	var res struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if json.Unmarshal(raw, &res) == nil && res.FrameTree.Frame.ID != "" {
		c.ctxMu.Lock()
		c.topFrameID = res.FrameTree.Frame.ID
		c.ctxMu.Unlock()
	}
}

func (c *Client) readLoop() {
	defer c.Close()
	for {
		data, err := c.ws.ReadMessage()
		if err != nil {
			c.failAllPending(err)
			return
		}
		var msg rpcMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.ID != 0 {
			c.pendingMu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.pendingMu.Unlock()
			if ok {
				var rErr error
				if msg.Error != nil {
					rErr = msg.Error
				}
				ch <- rpcResponse{Result: msg.Result, Err: rErr}
			}
			continue
		}
		c.handleEvent(msg.Method, msg.Params)
	}
}

func (c *Client) handleEvent(method string, params json.RawMessage) {
	switch method {
	case "Runtime.executionContextCreated":
		var ev struct {
			Context struct {
				ID      int    `json:"id"`
				Origin  string `json:"origin"`
				Name    string `json:"name"`
				AuxData struct {
					IsDefault bool   `json:"isDefault"`
					FrameID   string `json:"frameId"`
					Type      string `json:"type"`
				} `json:"auxData"`
			} `json:"context"`
		}
		if json.Unmarshal(params, &ev) == nil && ev.Context.ID > 0 {
			c.ctxMu.Lock()
			c.contexts[ev.Context.ID] = ExecutionContext{
				ID:        ev.Context.ID,
				FrameID:   ev.Context.AuxData.FrameID,
				IsDefault: ev.Context.AuxData.IsDefault,
				Origin:    ev.Context.Origin,
				Name:      ev.Context.Name,
			}
			c.ctxMu.Unlock()
		}
	case "Runtime.executionContextDestroyed":
		var ev struct {
			ExecutionContextID int `json:"executionContextId"`
		}
		if json.Unmarshal(params, &ev) == nil {
			c.ctxMu.Lock()
			delete(c.contexts, ev.ExecutionContextID)
			c.ctxMu.Unlock()
		}
	case "Runtime.executionContextsCleared":
		c.ctxMu.Lock()
		c.contexts = make(map[int]ExecutionContext)
		c.ctxMu.Unlock()
	case "Browser.downloadWillBegin", "Page.downloadWillBegin":
		var ev struct {
			SuggestedFilename string `json:"suggestedFilename"`
		}
		_ = json.Unmarshal(params, &ev)
		c.dlMu.Lock()
		c.dlStarted = true
		if ev.SuggestedFilename != "" {
			c.dlFilename = ev.SuggestedFilename
		}
		c.dlMu.Unlock()
	case "Browser.downloadProgress", "Page.downloadProgress":
		var ev struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &ev) == nil {
			c.dlMu.Lock()
			c.dlStarted = true
			switch ev.State {
			case "completed":
				c.dlCompleted = true
			case "canceled":
				c.dlCanceled = true
			}
			c.dlMu.Unlock()
		}
	}
}

func (c *Client) failAllPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for id, ch := range c.pending {
		ch <- rpcResponse{Err: err}
		delete(c.pending, id)
	}
}

// Closed returns a channel closed when the underlying CDP connection terminates.
func (c *Client) Closed() <-chan struct{} {
	return c.closedCh
}

// Close closes the WebSocket connection cleanly.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.closedCh)
		err = c.ws.Close()
		c.failAllPending(errors.New("cdp client closed"))
	})
	return err
}

// Call sends a CDP command and waits for its response.
func (c *Client) Call(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	req := rpcRequest{
		ID:     id,
		Method: method,
		Params: params,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	ch := make(chan rpcResponse, 1)
	c.pendingMu.Lock()
	select {
	case <-c.closedCh:
		c.pendingMu.Unlock()
		return nil, errors.New("cdp connection closed")
	default:
		c.pending[id] = ch
	}
	c.pendingMu.Unlock()

	if err := c.ws.WriteText(payload); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}

	select {
	case resp := <-ch:
		return resp.Result, resp.Err
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, ctx.Err()
	case <-c.closedCh:
		return nil, errors.New("cdp connection closed")
	}
}

// Navigate instructs the browser tab to navigate to targetURL.
func (c *Client) Navigate(ctx context.Context, targetURL string) error {
	_, err := c.Call(ctx, "Page.navigate", map[string]interface{}{
		"url": targetURL,
	})
	return err
}

// BringToFront brings the attached tab to front in Chrome.
func (c *Client) BringToFront(ctx context.Context) error {
	_, err := c.Call(ctx, "Page.bringToFront", nil)
	return err
}

// ActiveDefaultContexts returns all currently known default JS execution contexts,
// placing the top frame first followed by child iframes in descending ID order (newest first).
func (c *Client) ActiveDefaultContexts() []ExecutionContext {
	c.ctxMu.RLock()
	topID := c.topFrameID
	list := make([]ExecutionContext, 0, len(c.contexts))
	for _, ec := range c.contexts {
		if ec.IsDefault {
			list = append(list, ec)
		}
	}
	c.ctxMu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		iTop := topID != "" && list[i].FrameID == topID
		jTop := topID != "" && list[j].FrameID == topID
		if iTop != jTop {
			return iTop
		}
		return list[i].ID > list[j].ID
	})
	return list
}

// EvalJSON evaluates a JS expression in the specified execution context (0 = default top context)
// and unmarshals the returned JSON value into out.
func (c *Client) EvalJSON(ctx context.Context, contextID int, expression string, out interface{}) error {
	params := map[string]interface{}{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
	}
	if contextID > 0 {
		params["contextId"] = contextID
	}
	raw, err := c.Call(ctx, "Runtime.evaluate", params)
	if err != nil {
		return err
	}
	var resp struct {
		Result struct {
			Type        string          `json:"type"`
			Subtype     string          `json:"subtype"`
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("parse Runtime.evaluate: %w", err)
	}
	if resp.ExceptionDetails != nil {
		desc := resp.ExceptionDetails.Text
		if resp.ExceptionDetails.Exception != nil && resp.ExceptionDetails.Exception.Description != "" {
			desc = resp.ExceptionDetails.Exception.Description
		}
		return fmt.Errorf("js exception: %s", desc)
	}
	if out == nil || len(resp.Result.Value) == 0 || string(resp.Result.Value) == "null" {
		return nil
	}
	return json.Unmarshal(resp.Result.Value, out)
}

// ResetDownloadState clears tracked download events before initiating a new export click.
func (c *Client) ResetDownloadState() {
	c.dlMu.Lock()
	c.dlStarted = false
	c.dlCompleted = false
	c.dlCanceled = false
	c.dlFilename = ""
	c.dlMu.Unlock()
}

// DownloadStarted reports whether Chrome has emitted a downloadWillBegin/downloadProgress event since ResetDownloadState.
func (c *Client) DownloadStarted() bool {
	c.dlMu.Lock()
	defer c.dlMu.Unlock()
	return c.dlStarted
}

// SetDownloadBehavior configures silent downloads into downloadDir without prompting Save As dialogs.
func (c *Client) SetDownloadBehavior(ctx context.Context, downloadDir string) error {
	absDir, err := filepath.Abs(downloadDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return err
	}
	c.ResetDownloadState()

	_, err = c.Call(ctx, "Browser.setDownloadBehavior", map[string]interface{}{
		"behavior":      "allow",
		"downloadPath":  absDir,
		"eventsEnabled": true,
	})
	if err == nil {
		return nil
	}
	// Fallback for older Chromium builds that only expose Page.setDownloadBehavior
	_, err2 := c.Call(ctx, "Page.setDownloadBehavior", map[string]interface{}{
		"behavior":     "allow",
		"downloadPath": absDir,
	})
	if err2 != nil {
		return fmt.Errorf("setDownloadBehavior failed (Browser=%v, Page=%v)", err, err2)
	}
	return nil
}

// WaitForDownload waits until a newly downloaded file completes inside the dedicated downloadDir.
func (c *Client) WaitForDownload(ctx context.Context, downloadDir string, timeout time.Duration, onTick func(elapsed time.Duration)) (string, error) {
	start := time.Now()
	deadline := start.Add(timeout)
	lastTickReport := start

	var candidatePath string
	var candidateSize int64
	var candidateSeenAt time.Time

	for {
		c.dlMu.Lock()
		canceled := c.dlCanceled
		completed := c.dlCompleted
		c.dlMu.Unlock()

		if canceled {
			return "", errors.New("浏览器取消了文件下载")
		}

		entries, err := os.ReadDir(downloadDir)
		if err == nil {
			hasInProgress := false
			var readyFile string
			var readySize int64

			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				lower := strings.ToLower(name)
				if strings.HasPrefix(name, ".") || strings.HasSuffix(lower, ".crdownload") || strings.HasSuffix(lower, ".tmp") || strings.HasSuffix(lower, ".part") {
					hasInProgress = true
					continue
				}
				info, iErr := e.Info()
				if iErr == nil && info.Size() > 0 {
					readyFile = filepath.Join(downloadDir, name)
					readySize = info.Size()
				}
			}

			if readyFile != "" && !hasInProgress {
				if completed {
					return readyFile, nil
				}
				if candidatePath == readyFile && candidateSize == readySize {
					if time.Since(candidateSeenAt) >= 350*time.Millisecond {
						return readyFile, nil
					}
				} else {
					candidatePath = readyFile
					candidateSize = readySize
					candidateSeenAt = time.Now()
				}
			}
		}

		if time.Now().After(deadline) {
			return "", fmt.Errorf("等待导出文件下载超时（>%v）", timeout.Round(time.Second))
		}
		if onTick != nil && time.Since(lastTickReport) >= 2*time.Second {
			lastTickReport = time.Now()
			onTick(time.Since(start))
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

