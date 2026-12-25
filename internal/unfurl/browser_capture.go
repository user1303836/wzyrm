package unfurl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	browserCaptureTimeout     = 10 * time.Second
	browserLoadWait           = 6 * time.Second
	browserMaxRequests        = 48
	browserMaxSingleBodyBytes = 2 * 1024 * 1024
	browserMaxTotalBodyBytes  = 8 * 1024 * 1024
	browserMaxCDPFrameBytes   = 8 * 1024 * 1024
	browserFetchConcurrency   = 4
)

var (
	ErrBrowserUnavailable = errors.New("headless browser binary unavailable")
	ErrBrowserCapture     = errors.New("headless browser capture failed")
)

// CapturedPage holds post-hydration HTML returned by an isolated headless browser.
// Callers MUST still run this HTML through the pure-Go extractor and sanitizers.
type CapturedPage struct {
	HTML               []byte
	FinalURL           string
	CanvasCount        int
	FailedSubresources int
}

// BrowserCapturer renders JS-heavy / <canvas> pages inside an egress-controlled browser.
type BrowserCapturer interface {
	Available() bool
	Capture(ctx context.Context, targetURL string, client *http.Client) (*CapturedPage, error)
}

// CDPBrowserCapturer uses a local Chromium/Chrome binary over --remote-debugging-pipe
// with CDP Fetch.enable routing every network request through Go's SSRF-safe http.Client.
type CDPBrowserCapturer struct {
	binPath string
	sem     chan struct{}
	timeout time.Duration
}

// NewAutoBrowserCapturer probes for an already-installed Chromium-family browser.
// Returns a non-nil capturer whose Available() reports false if none is installed.
func NewAutoBrowserCapturer() *CDPBrowserCapturer {
	return &CDPBrowserCapturer{
		binPath: detectBrowserBinary(),
		sem:     make(chan struct{}, 1),
		timeout: browserCaptureTimeout,
	}
}

// NewCDPBrowserCapturer creates a capturer pinned to an explicit binary path.
func NewCDPBrowserCapturer(binPath string) *CDPBrowserCapturer {
	return &CDPBrowserCapturer{
		binPath: strings.TrimSpace(binPath),
		sem:     make(chan struct{}, 1),
		timeout: browserCaptureTimeout,
	}
}

func (c *CDPBrowserCapturer) Available() bool {
	if c == nil || c.binPath == "" || runtime.GOOS == "windows" {
		return false
	}
	info, err := os.Stat(c.binPath)
	return err == nil && !info.IsDir()
}

func detectBrowserBinary() string {
	if env := strings.TrimSpace(os.Getenv("WZYRM_BROWSER_BIN")); env != "" {
		lower := strings.ToLower(env)
		if lower == "off" || lower == "none" || lower == "0" || lower == "false" {
			return ""
		}
		if info, err := os.Stat(env); err == nil && !info.IsDir() {
			return env
		}
		if p, err := exec.LookPath(env); err == nil {
			return p
		}
		return ""
	}
	if runtime.GOOS == "windows" {
		return ""
	}

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if matches, err := filepath.Glob(filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium_headless_shell-*", "chrome-*", "chrome-headless-shell")); err == nil {
				candidates = append(candidates, matches...)
			}
		}
	default:
		for _, name := range []string{
			"google-chrome",
			"google-chrome-stable",
			"chromium",
			"chromium-browser",
			"brave-browser",
			"microsoft-edge",
		} {
			if p, err := exec.LookPath(name); err == nil {
				return p
			}
		}
	}

	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func (c *CDPBrowserCapturer) Capture(ctx context.Context, targetURL string, client *http.Client) (*CapturedPage, error) {
	if !c.Available() {
		return nil, ErrBrowserUnavailable
	}
	u, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("%w: invalid url", ErrBrowserCapture)
	}
	if client == nil {
		return nil, fmt.Errorf("%w: missing http client", ErrBrowserCapture)
	}

	timeout := c.timeout
	if timeout <= 0 {
		timeout = browserCaptureTimeout
	}
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-opCtx.Done():
		return nil, opCtx.Err()
	}

	profileDir, err := os.MkdirTemp("", "wzyrm-cdp-*")
	if err != nil {
		return nil, fmt.Errorf("%w: profile dir: %v", ErrBrowserCapture, err)
	}
	defer os.RemoveAll(profileDir)
	_ = os.Chmod(profileDir, 0o700)

	toChildR, toChildW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("%w: pipe in: %v", ErrBrowserCapture, err)
	}
	fromChildR, fromChildW, err := os.Pipe()
	if err != nil {
		_ = toChildR.Close()
		_ = toChildW.Close()
		return nil, fmt.Errorf("%w: pipe out: %v", ErrBrowserCapture, err)
	}

	headlessFlag := "--headless=new"
	baseName := strings.ToLower(filepath.Base(c.binPath))
	if strings.Contains(baseName, "headless-shell") || strings.Contains(baseName, "headless_shell") {
		headlessFlag = "--headless"
	}

	args := []string{
		headlessFlag,
		"--remote-debugging-pipe",
		"--user-data-dir=" + profileDir,
		"--host-resolver-rules=MAP * ~NOTFOUND",
		"--disable-quic",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-domain-reliability",
		"--disable-sync",
		"--disable-extensions",
		"--disable-default-apps",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--metrics-recording-only",
		"--mute-audio",
		"--hide-scrollbars",
		"--disable-dev-shm-usage",
		"--window-size=1280,900",
		"about:blank",
	}

	cmd := exec.CommandContext(opCtx, c.binPath, args...)
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.ExtraFiles = []*os.File{toChildR, fromChildW}

	if err := cmd.Start(); err != nil {
		_ = toChildR.Close()
		_ = toChildW.Close()
		_ = fromChildR.Close()
		_ = fromChildW.Close()
		return nil, fmt.Errorf("%w: start browser: %v", ErrBrowserCapture, err)
	}
	// Close child-owned pipe ends immediately in parent so EOF propagates cleanly on exit.
	_ = toChildR.Close()
	_ = fromChildW.Close()

	// Wrap caller client so Chromium handles redirects cleanly while EVERY hop passes through Fetch.enable + safeDialContext.
	fetchClient := &http.Client{
		Transport: client.Transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	conn := newCDPPipeConn(toChildW, fromChildR)
	defer func() {
		conn.close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	page, err := runCDPCaptureSession(opCtx, conn, u.String(), fetchClient)
	if err != nil {
		return nil, err
	}
	return page, nil
}

type cdpEnvelope struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpEvent struct {
	SessionID string
	Method    string
	Params    json.RawMessage
}

type cdpPipeConn struct {
	inW      *os.File
	outR     *os.File
	writeMu  sync.Mutex
	pendMu   sync.Mutex
	pending  map[int64]chan cdpEnvelope
	nextID   atomic.Int64
	events   chan cdpEvent
	done     chan struct{}
	closeOne sync.Once
	wg       sync.WaitGroup
}

func newCDPPipeConn(inW, outR *os.File) *cdpPipeConn {
	c := &cdpPipeConn{
		inW:     inW,
		outR:    outR,
		pending: make(map[int64]chan cdpEnvelope),
		events:  make(chan cdpEvent, 128),
		done:    make(chan struct{}),
	}
	c.wg.Add(1)
	go c.readLoop()
	return c
}

func (c *cdpPipeConn) close() {
	c.closeOne.Do(func() {
		close(c.done)
		_ = c.inW.Close()
		_ = c.outR.Close()
	})
	c.wg.Wait()
}

func (c *cdpPipeConn) readLoop() {
	defer c.wg.Done()
	reader := bufio.NewReaderSize(c.outR, 64*1024)
	for {
		raw, err := readCDPFrame(reader, browserMaxCDPFrameBytes)
		if err != nil {
			c.failAllPending()
			return
		}
		if len(raw) == 0 {
			continue
		}
		var env cdpEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		if env.ID != 0 {
			c.pendMu.Lock()
			ch := c.pending[env.ID]
			delete(c.pending, env.ID)
			c.pendMu.Unlock()
			if ch != nil {
				ch <- env
			}
			continue
		}
		if env.Method != "" {
			select {
			case c.events <- cdpEvent{SessionID: env.SessionID, Method: env.Method, Params: env.Params}:
			case <-c.done:
				return
			}
		}
	}
}

func readCDPFrame(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf bytes.Buffer
	for {
		chunk, err := r.ReadSlice(0)
		if len(chunk) > 0 {
			if buf.Len()+len(chunk) > maxBytes {
				return nil, errors.New("cdp frame exceeds limit")
			}
			buf.Write(chunk)
		}
		if err == nil {
			data := buf.Bytes()
			if len(data) > 0 && data[len(data)-1] == 0 {
				data = data[:len(data)-1]
			}
			return data, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, err
	}
}

func (c *cdpPipeConn) failAllPending() {
	c.pendMu.Lock()
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.pendMu.Unlock()
}

func (c *cdpPipeConn) call(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	reqObj := map[string]any{
		"id":     id,
		"method": method,
	}
	if sessionID != "" {
		reqObj["sessionId"] = sessionID
	}
	if params != nil {
		reqObj["params"] = params
	}
	payload, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}
	payload = append(payload, 0)

	respCh := make(chan cdpEnvelope, 1)
	c.pendMu.Lock()
	c.pending[id] = respCh
	c.pendMu.Unlock()

	c.writeMu.Lock()
	_, wErr := c.inW.Write(payload)
	c.writeMu.Unlock()
	if wErr != nil {
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return nil, wErr
	}

	select {
	case env, ok := <-respCh:
		if !ok {
			return nil, errors.New("cdp pipe closed")
		}
		if env.Error != nil {
			return nil, fmt.Errorf("cdp %s error %d: %s", method, env.Error.Code, env.Error.Message)
		}
		return env.Result, nil
	case <-ctx.Done():
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("cdp pipe closed")
	}
}

type cdpFetchPausedParams struct {
	RequestID    string `json:"requestId"`
	ResourceType string `json:"resourceType"`
	Request      struct {
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
	} `json:"request"`
}

func runCDPCaptureSession(ctx context.Context, conn *cdpPipeConn, targetURL string, fetchClient *http.Client) (*CapturedPage, error) {
	rawTarget, err := conn.call(ctx, "", "Target.createTarget", map[string]any{
		"url": "about:blank",
	})
	if err != nil {
		return nil, fmt.Errorf("%w: create target: %v", ErrBrowserCapture, err)
	}
	var targetRes struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(rawTarget, &targetRes); err != nil || targetRes.TargetID == "" {
		return nil, fmt.Errorf("%w: missing targetId", ErrBrowserCapture)
	}

	rawAttach, err := conn.call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": targetRes.TargetID,
		"flatten":  true,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: attach target: %v", ErrBrowserCapture, err)
	}
	var attachRes struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(rawAttach, &attachRes); err != nil || attachRes.SessionID == "" {
		return nil, fmt.Errorf("%w: missing sessionId", ErrBrowserCapture)
	}
	sid := attachRes.SessionID

	if _, err := conn.call(ctx, sid, "Page.enable", nil); err != nil {
		return nil, fmt.Errorf("%w: Page.enable: %v", ErrBrowserCapture, err)
	}
	if _, err := conn.call(ctx, sid, "Runtime.enable", nil); err != nil {
		return nil, fmt.Errorf("%w: Runtime.enable: %v", ErrBrowserCapture, err)
	}
	// Enable Fetch interception across ALL URL patterns BEFORE any navigation starts.
	if _, err := conn.call(ctx, sid, "Fetch.enable", map[string]any{
		"patterns": []map[string]any{
			{"urlPattern": "*", "requestStage": "Request"},
		},
	}); err != nil {
		return nil, fmt.Errorf("%w: Fetch.enable: %v", ErrBrowserCapture, err)
	}

	evCtx, evCancel := context.WithCancel(ctx)
	loadFired := make(chan struct{}, 1)
	var (
		fetchWG    sync.WaitGroup
		fetchSem   = make(chan struct{}, browserFetchConcurrency)
		reqCount   atomic.Int64
		totalBytes atomic.Int64
		failedDeps atomic.Int64
	)

	fetchWG.Add(1)
	go func() {
		defer fetchWG.Done()
		for {
			select {
			case <-evCtx.Done():
				return
			case <-conn.done:
				return
			case ev := <-conn.events:
				if ev.SessionID != sid {
					continue
				}
				switch ev.Method {
				case "Page.loadEventFired":
					select {
					case loadFired <- struct{}{}:
					default:
					}
				case "Fetch.requestPaused":
					var p cdpFetchPausedParams
					if err := json.Unmarshal(ev.Params, &p); err != nil || p.RequestID == "" {
						continue
					}
					select {
					case fetchSem <- struct{}{}:
						fetchWG.Add(1)
						go func(params cdpFetchPausedParams) {
							defer fetchWG.Done()
							defer func() { <-fetchSem }()
							handleCDPFetchPaused(evCtx, conn, sid, fetchClient, params, &reqCount, &totalBytes, &failedDeps)
						}(p)
					case <-evCtx.Done():
						return
					}
				}
			}
		}
	}()
	defer func() {
		evCancel()
		fetchWG.Wait()
	}()

	navRaw, err := conn.call(ctx, sid, "Page.navigate", map[string]any{"url": targetURL})
	if err != nil {
		return nil, fmt.Errorf("%w: navigate: %v", ErrBrowserCapture, err)
	}
	var navRes struct {
		ErrorText string `json:"errorText"`
	}
	_ = json.Unmarshal(navRaw, &navRes)
	if strings.TrimSpace(navRes.ErrorText) != "" {
		return nil, fmt.Errorf("%w: navigation error: %s", ErrBrowserCapture, navRes.ErrorText)
	}

	loadTimer := time.NewTimer(browserLoadWait)
	defer loadTimer.Stop()
	select {
	case <-loadFired:
	case <-loadTimer.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// Allow client-side chart/diagram scripts two animation frames to paint canvases & insert CSSOM rules.
	evalRaw, err := conn.call(ctx, sid, "Runtime.evaluate", map[string]any{
		"expression":    browserSnapshotJS,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: evaluate snapshot: %v", ErrBrowserCapture, err)
	}
	var evalRes struct {
		Result struct {
			Value struct {
				HTML        string `json:"html"`
				FinalURL    string `json:"finalURL"`
				CanvasCount int    `json:"canvasCount"`
			} `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(evalRaw, &evalRes); err != nil {
		return nil, fmt.Errorf("%w: decode snapshot: %v", ErrBrowserCapture, err)
	}
	if evalRes.ExceptionDetails != nil {
		return nil, fmt.Errorf("%w: snapshot exception: %s", ErrBrowserCapture, evalRes.ExceptionDetails.Text)
	}
	rawHTML := []byte(evalRes.Result.Value.HTML)
	if len(rawHTML) == 0 {
		return nil, fmt.Errorf("%w: empty snapshot html", ErrBrowserCapture)
	}
	if len(rawHTML) > maxArticleHTMLBytes {
		rawHTML = rawHTML[:maxArticleHTMLBytes]
	}
	finalURL := strings.TrimSpace(evalRes.Result.Value.FinalURL)
	if finalURL == "" || (!strings.HasPrefix(finalURL, "http://") && !strings.HasPrefix(finalURL, "https://")) {
		finalURL = targetURL
	}
	return &CapturedPage{
		HTML:               rawHTML,
		FinalURL:           finalURL,
		CanvasCount:        evalRes.Result.Value.CanvasCount,
		FailedSubresources: int(failedDeps.Load()),
	}, nil
}

func isAllowedCaptureResourceType(rt string) bool {
	switch strings.ToLower(strings.TrimSpace(rt)) {
	case "", "document", "stylesheet", "script", "image", "font", "xhr", "fetch":
		return true
	default:
		return false
	}
}

func isDependentCaptureResource(rt string) bool {
	switch strings.ToLower(strings.TrimSpace(rt)) {
	case "script", "stylesheet", "xhr", "fetch":
		return true
	default:
		return false
	}
}

func handleCDPFetchPaused(
	ctx context.Context,
	conn *cdpPipeConn,
	sid string,
	client *http.Client,
	p cdpFetchPausedParams,
	reqCount, totalBytes, failedDeps *atomic.Int64,
) {
	isDep := isDependentCaptureResource(p.ResourceType)
	fail := func() {
		if isDep && failedDeps != nil {
			failedDeps.Add(1)
		}
		_, _ = conn.call(ctx, sid, "Fetch.failRequest", map[string]any{
			"requestId":   p.RequestID,
			"errorReason": "BlockedByClient",
		})
	}

	if reqCount.Add(1) > browserMaxRequests {
		fail()
		return
	}
	method := strings.ToUpper(strings.TrimSpace(p.Request.Method))
	if method != http.MethodGet && method != http.MethodHead {
		fail()
		return
	}
	if !isAllowedCaptureResourceType(p.ResourceType) {
		fail()
		return
	}
	u, err := url.Parse(strings.TrimSpace(p.Request.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		fail()
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, u.String(), nil)
	if err != nil {
		fail()
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/1.0; +https://github.com/user1303836/wzyrm)")
	for k, v := range p.Request.Headers {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "accept", "accept-language":
			req.Header.Set(k, v)
		case "referer":
			if ru, err := url.Parse(strings.TrimSpace(v)); err == nil && (ru.Scheme == "http" || ru.Scheme == "https") && ru.User == nil {
				req.Header.Set("Referer", ru.String())
			}
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		fail()
		return
	}
	defer resp.Body.Close()
	if isDep && resp.StatusCode >= http.StatusBadRequest && failedDeps != nil {
		failedDeps.Add(1)
	}

	rem := int64(browserMaxTotalBodyBytes) - totalBytes.Load()
	if rem <= 0 {
		fail()
		return
	}
	limit := min(int64(browserMaxSingleBodyBytes), rem)
	if resp.ContentLength > limit {
		fail()
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		fail()
		return
	}
	if totalBytes.Add(int64(len(body))) > browserMaxTotalBodyBytes {
		fail()
		return
	}

	var headers []map[string]string
	for k, vals := range resp.Header {
		switch strings.ToLower(k) {
		case "location":
			for _, v := range vals {
				resolved, ok := safeCaptureRedirectLocation(u, v)
				if !ok {
					fail()
					return
				}
				headers = append(headers, map[string]string{"name": k, "value": resolved})
			}
		case "content-type", "access-control-allow-origin", "cache-control":
			for _, v := range vals {
				headers = append(headers, map[string]string{"name": k, "value": v})
			}
		}
	}
	_, _ = conn.call(ctx, sid, "Fetch.fulfillRequest", map[string]any{
		"requestId":       p.RequestID,
		"responseCode":    resp.StatusCode,
		"responseHeaders": headers,
		"body":            base64.StdEncoding.EncodeToString(body),
	})
}

func safeCaptureRedirectLocation(base *url.URL, raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	resolved := parsed
	if base != nil {
		resolved = base.ResolveReference(parsed)
	}
	scheme := strings.ToLower(resolved.Scheme)
	if (scheme != "http" && scheme != "https") || resolved.Host == "" || resolved.User != nil {
		return "", false
	}
	return resolved.String(), true
}

const browserSnapshotJS = `(async () => {
	await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 150))));
	const maxCanvasBytes = 1500000;
	let totalCanvasBytes = 0;
	let canvasCount = 0;

	const isCanvasPainted = (canvas) => {
		try {
			const w = canvas.width | 0, h = canvas.height | 0;
			if (w < 16 || h < 16) return false;
			const ctx = canvas.getContext('2d');
			if (!ctx) return true;
			const stepX = Math.max(1, Math.floor(w / 16));
			const stepY = Math.max(1, Math.floor(h / 16));
			const data = ctx.getImageData(0, 0, w, h).data;
			for (let y = 0; y < h; y += stepY) {
				for (let x = 0; x < w; x += stepX) {
					if (data[(y * w + x) * 4 + 3] > 8) return true;
				}
			}
			return false;
		} catch (_) {
			return true;
		}
	};

	for (const canvas of Array.from(document.querySelectorAll('canvas'))) {
		try {
			const rect = canvas.getBoundingClientRect();
			const w = Math.round(rect.width || canvas.width || 0);
			const h = Math.round(rect.height || canvas.height || 0);
			if (w < 32 || h < 32) continue;
			if (!isCanvasPainted(canvas)) continue;
			const dataURL = canvas.toDataURL('image/png');
			if (!dataURL || !dataURL.startsWith('data:image/png;base64,')) continue;
			if (dataURL.length > maxCanvasBytes || totalCanvasBytes + dataURL.length > 4000000) continue;
			totalCanvasBytes += dataURL.length;
			const img = document.createElement('img');
			img.setAttribute('data-wzyrm-canvas-snapshot', '1');
			img.setAttribute('src', dataURL);
			img.setAttribute('width', String(w));
			img.setAttribute('height', String(h));
			const label = (canvas.getAttribute('aria-label') || canvas.getAttribute('title') || 'Chart').trim();
			img.setAttribute('alt', label || 'Chart');
			canvas.replaceWith(img);
			canvasCount++;
		} catch (_) {}
	}

	let cssomBytes = 0;
	const cssomParts = [];
	const collectSheet = (sheet) => {
		try {
			const rules = sheet.cssRules;
			if (!rules || !rules.length) return;
			const text = Array.from(rules).map(r => r.cssText).join('\n');
			if (!text || cssomBytes + text.length > 524288) return;
			cssomBytes += text.length;
			cssomParts.push(text);
		} catch (_) {}
	};
	for (const sheet of Array.from(document.styleSheets || [])) {
		const owner = sheet.ownerNode;
		if (owner && owner.tagName === 'STYLE' && (owner.textContent || '').trim().length < 8) {
			collectSheet(sheet);
		}
	}
	if (Array.isArray(document.adoptedStyleSheets)) {
		for (const sheet of document.adoptedStyleSheets) {
			collectSheet(sheet);
		}
	}
	if (cssomParts.length > 0 && document.head) {
		const styleEl = document.createElement('style');
		styleEl.setAttribute('data-wzyrm-cssom', '1');
		styleEl.textContent = cssomParts.join('\n');
		document.head.appendChild(styleEl);
	}

	return {
		html: '<!doctype html>\n' + document.documentElement.outerHTML,
		finalURL: String(location.href || ''),
		canvasCount
	};
})()`
