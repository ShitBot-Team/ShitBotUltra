package chromium

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/packagefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/render"
)

type Browser struct {
	Executable string
	Version    string
}

// ProbeResult contains the exact CDP Browser.getVersion output for an executable.
type ProbeResult struct {
	Product   string `json:"product"`
	Revision  string `json:"revision"`
	UserAgent string `json:"user_agent"`
	JSVersion string `json:"js_version"`
}

type cdpVersionResult struct {
	Product   string `json:"product"`
	Revision  string `json:"revision"`
	UserAgent string `json:"userAgent"`
	JSVersion string `json:"jsVersion"`
}

// Probe starts a temporary headless browser instance with the same sandbox-safe
// flags used for rendering and reads the exact CDP Browser.getVersion metadata.
func Probe(ctx context.Context, executable string) (ProbeResult, error) {
	if !securefs.IsExecutableFile(executable) {
		return ProbeResult{}, errors.New("browser executable not found")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	bp, err := startBrowserProcess(probeCtx, executable)
	if err != nil {
		return ProbeResult{}, err
	}
	defer bp.Close()
	return probeEndpoint(probeCtx, bp.wsURL)
}

func probeEndpoint(ctx context.Context, wsURL string) (ProbeResult, error) {
	client, err := dialCDP(ctx, wsURL)
	if err != nil {
		return ProbeResult{}, err
	}
	defer client.Close()

	var ver cdpVersionResult
	if err := client.Call(ctx, "", "Browser.getVersion", nil, &ver); err != nil {
		return ProbeResult{}, err
	}
	result := ProbeResult{
		Product:   strings.TrimSpace(ver.Product),
		Revision:  strings.TrimSpace(ver.Revision),
		UserAgent: strings.TrimSpace(ver.UserAgent),
		JSVersion: strings.TrimSpace(ver.JSVersion),
	}
	if result.Product == "" {
		return ProbeResult{}, errors.New("browser returned empty product version")
	}
	return result, nil
}

func (b Browser) Capture(ctx context.Context, dir string, manifest render.Manifest, request render.Request) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	prefix := "/" + securefs.ID() + "/"
	origin := "http://" + listener.Addr().String()
	assets := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		if !packagefs.SafePath(name) {
			http.NotFound(w, r)
			return
		}
		file, err := root.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-same-origin; default-src 'self' data: blob:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
		http.ServeContent(w, r, name, info.ModTime(), file)
	})}
	defer assets.Close()
	go func() { _ = assets.Serve(listener) }()

	bp, err := startBrowserProcess(ctx, b.Executable)
	if err != nil {
		return nil, err
	}
	defer bp.Close()

	entry := origin + (&url.URL{Path: prefix + manifest.Entry}).String()
	return b.captureEndpoint(ctx, bp.wsURL, origin+prefix, entry, manifest, request)
}

func (b Browser) captureEndpoint(ctx context.Context, wsURL, allowedPrefix, entry string, manifest render.Manifest, request render.Request) ([]byte, error) {
	client, err := dialCDP(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	var ver cdpVersionResult
	if err := client.Call(ctx, "", "Browser.getVersion", nil, &ver); err != nil {
		return nil, err
	}
	if strings.TrimSpace(ver.Product) != b.Version {
		return nil, errors.New("Chromium version does not match configured browser_version")
	}

	var targetResp struct {
		TargetID string `json:"targetId"`
	}
	if err := client.Call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &targetResp); err != nil {
		return nil, err
	}
	var attachResp struct {
		SessionID string `json:"sessionId"`
	}
	if err := client.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": targetResp.TargetID, "flatten": true}, &attachResp); err != nil {
		return nil, err
	}
	sessionID := attachResp.SessionID

	loadCh := make(chan struct{}, 1)
	client.SetEventHandler(func(evSession, method string, params json.RawMessage) {
		if evSession != sessionID {
			return
		}
		switch method {
		case "Page.loadEventFired":
			select {
			case loadCh <- struct{}{}:
			default:
			}
		case "Fetch.requestPaused":
			var paused struct {
				RequestID string `json:"requestId"`
				Request   struct {
					URL string `json:"url"`
				} `json:"request"`
			}
			if json.Unmarshal(params, &paused) != nil || paused.RequestID == "" {
				return
			}
			go func() {
				if strings.HasPrefix(paused.Request.URL, allowedPrefix) || strings.HasPrefix(paused.Request.URL, "data:") {
					_ = client.Call(ctx, sessionID, "Fetch.continueRequest", map[string]any{"requestId": paused.RequestID}, nil)
				} else {
					_ = client.Call(ctx, sessionID, "Fetch.failRequest", map[string]any{"requestId": paused.RequestID, "errorReason": "BlockedByClient"}, nil)
				}
			}()
		}
	})

	if err := client.Call(ctx, sessionID, "Page.enable", nil, nil); err != nil {
		return nil, err
	}
	if err := client.Call(ctx, sessionID, "Fetch.enable", map[string]any{
		"patterns": []map[string]any{{"urlPattern": "*"}},
	}, nil); err != nil {
		return nil, err
	}
	if err := client.Call(ctx, sessionID, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             int64(request.Width),
		"height":            int64(request.Height),
		"deviceScaleFactor": request.Scale,
		"mobile":            false,
	}, nil); err != nil {
		return nil, err
	}

	if len(request.Theme) == 0 {
		request.Theme = json.RawMessage(`{}`)
	}
	contextData, err := json.Marshal(map[string]any{"data": request.Data, "theme": request.Theme, "locale": request.Locale, "template": manifest.ID, "version": manifest.Version})
	if err != nil {
		return nil, err
	}
	initScript := `globalThis.__sbuReady=false;Object.defineProperty(globalThis,"ultra",{writable:false,value:Object.freeze({context:` + string(contextData) + `,ready:()=>{globalThis.__sbuReady=true;}})});`
	if err := client.Call(ctx, sessionID, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": initScript}, nil); err != nil {
		return nil, err
	}

	var navResp struct {
		ErrorText string `json:"errorText"`
	}
	if err := client.Call(ctx, sessionID, "Page.navigate", map[string]any{"url": entry}, &navResp); err != nil {
		return nil, err
	}
	if navResp.ErrorText != "" {
		return nil, fmt.Errorf("navigation failed: %s", navResp.ErrorText)
	}
	select {
	case <-loadCh:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	css, _ := json.Marshal(request.CSS)
	if _, err := evaluateJS(ctx, client, sessionID, `(()=>{const style=document.createElement('style');style.textContent=`+string(css)+`;document.head.appendChild(style)})()`, false); err != nil {
		return nil, err
	}
	if err := pollReady(ctx, client, sessionID); err != nil {
		return nil, err
	}
	if _, err := evaluateJS(ctx, client, sessionID, `(async()=>{await document.fonts.ready;await Promise.all(Array.from(document.images).map(image=>image.complete?Promise.resolve():new Promise(resolve=>{image.onload=resolve;image.onerror=resolve})));await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))})()`, true); err != nil {
		return nil, err
	}

	format := "png"
	if request.Format == "jpeg" {
		format = "jpeg"
	}
	captureParams := map[string]any{
		"format":                format,
		"captureBeyondViewport": false,
		"clip": map[string]any{
			"x":      0,
			"y":      0,
			"width":  float64(request.Width),
			"height": float64(request.Height),
			"scale":  1,
		},
	}
	if format == "jpeg" {
		captureParams["quality"] = 90
	}
	var shotResp struct {
		Data string `json:"data"`
	}
	if err := client.Call(ctx, sessionID, "Page.captureScreenshot", captureParams, &shotResp); err != nil {
		return nil, err
	}
	output, err := base64.StdEncoding.DecodeString(shotResp.Data)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 || len(output) > packagefs.MaxFileBytes {
		return nil, errors.New("render output exceeds size limit")
	}
	return output, nil
}

func pollReady(ctx context.Context, client *cdpClient, sessionID string) error {
	for {
		val, err := evaluateJS(ctx, client, sessionID, `Boolean(globalThis.__sbuReady===true)`, false)
		if err != nil {
			return err
		}
		var ready bool
		if json.Unmarshal(val, &ready) == nil && ready {
			return nil
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

func evaluateJS(ctx context.Context, client *cdpClient, sessionID, expression string, awaitPromise bool) (json.RawMessage, error) {
	var resp struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := client.Call(ctx, sessionID, "Runtime.evaluate", map[string]any{
		"expression":    expression,
		"awaitPromise":  awaitPromise,
		"returnByValue": true,
	}, &resp)
	if err != nil {
		return nil, err
	}
	if resp.ExceptionDetails != nil {
		if resp.ExceptionDetails.Exception != nil && resp.ExceptionDetails.Exception.Description != "" {
			return nil, errors.New(resp.ExceptionDetails.Exception.Description)
		}
		if resp.ExceptionDetails.Text != "" {
			return nil, errors.New(resp.ExceptionDetails.Text)
		}
		return nil, errors.New("script evaluation failed")
	}
	return resp.Result.Value, nil
}
