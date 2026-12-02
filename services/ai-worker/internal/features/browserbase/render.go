package browserbase

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"lolo.local/ai-worker/internal/meter"
	v1 "lolo.local/contracts/v1"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type cdp struct {
	conn                      *websocket.Conn
	session                   string
	id                        int
	frames                    map[string]string
	requests                  map[string]string
	caption                   bool
	preview                   *Preview
	hosts                     []string
	omittedHosts              []string
	mainFrame, documentLoader string
	documentStatus            int
}
type message struct {
	SessionID string
	ID        int
	Method    string
	Result    json.RawMessage
	Error     *struct{ Message string }
	Params    struct {
		SessionID        string
		TargetInfo       struct{ TargetID, Type string }
		ExceptionDetails struct {
			Text      string
			Exception struct{ Description string }
		}
		Response struct {
			Status float64
			URL    string
		}
		ErrorText               string
		FrameID, LoaderID, Type string
		RequestID               string
		Request                 struct{ URL, Method string }
	}
}

func (c *cdp) send(ctx context.Context, method string, args any) (int, error) {
	return c.sendTo(ctx, c.session, method, args)
}
func (c *cdp) sendTo(ctx context.Context, session, method string, args any) (int, error) {
	c.id++
	p := map[string]any{"id": c.id, "method": method, "params": args}
	if session != "" {
		p["sessionId"] = session
	}
	return c.id, wsjson.Write(ctx, c.conn, p)
}
func (c *cdp) call(ctx context.Context, method string, args, out any) error {
	id, e := c.send(ctx, method, args)
	if e != nil {
		return e
	}
	for {
		var m message
		if e = wsjson.Read(ctx, c.conn, &m); e != nil {
			return e
		}
		if c.mainFrame != "" && m.Method == "Network.responseReceived" && m.SessionID == c.session && m.Params.Type == "Document" && m.Params.FrameID == c.mainFrame {
			c.documentLoader = m.Params.LoaderID
			c.documentStatus = int(m.Params.Response.Status)
		}
		if c.frames != nil && m.Method == "Target.attachedToTarget" {
			child := m.Params.SessionID
			if m.Params.TargetInfo.Type == "iframe" {
				c.frames[m.Params.TargetInfo.TargetID] = child
				for _, cmd := range []string{"Fetch.enable", "Runtime.enable", "Network.enable", "Page.enable"} {
					if _, e = c.sendTo(ctx, child, cmd, map[string]any{}); e != nil {
						return e
					}
				}
			}
			if _, e = c.sendTo(ctx, child, "Runtime.runIfWaitingForDebugger", map[string]any{}); e != nil {
				return e
			}
		}
		if c.preview != nil && len(c.preview.Errors) < 24 {
			var msg string
			switch m.Method {
			case "Network.requestWillBeSent":
				if u, e := url.Parse(m.Params.Request.URL); e == nil && len(c.requests) < 1024 && u.Scheme == "https" {
					c.requests[m.Params.RequestID] = u.Hostname() + u.EscapedPath()
				}
			case "Runtime.exceptionThrown":
				msg = m.Params.ExceptionDetails.Exception.Description
				if msg == "" {
					msg = m.Params.ExceptionDetails.Text
				}
			case "Network.responseReceived":
				if m.Params.Response.Status >= 400 && !strings.HasSuffix(m.Params.Response.URL, "/favicon.ico") {
					u, _ := url.Parse(m.Params.Response.URL)
					if u != nil {
						msg = "HTTP " + strconv.Itoa(int(m.Params.Response.Status)) + " " + u.Hostname() + u.EscapedPath()
					}
				}
			case "Network.loadingFailed":
				if resource := c.requests[m.Params.RequestID]; resource != "" && !strings.HasSuffix(resource, "/favicon.ico") && m.Params.ErrorText != "net::ERR_ABORTED" {
					msg = m.Params.ErrorText + " " + resource
				}
			}
			if msg != "" {
				r := []rune(msg)
				c.preview.Errors = append(c.preview.Errors, string(r[:min(len(r), 240)]))
			}
		}
		if m.Method == "Fetch.requestPaused" {
			request := m.Params.Request
			target, err := public(ctx, request.URL)
			allowed := err == nil && slices.Contains(c.hosts, target.Hostname()) && request.Method == "GET"
			if c.mainFrame != "" && !allowed && err == nil && request.Method == "GET" && len(c.omittedHosts) < 12 && !slices.Contains(c.omittedHosts, target.Hostname()) {
				c.omittedHosts = append(c.omittedHosts, target.Hostname())
			}
			if c.caption && err == nil && request.Method == "POST" && target.Scheme == "https" && target.Host == "www.youtube.com" && target.Path == "/youtubei/v1/get_transcript" {
				allowed = true
			}
			follow := "Fetch.continueRequest"
			params := map[string]any{"requestId": m.Params.RequestID}
			if !allowed {
				follow = "Fetch.failRequest"
				params["errorReason"] = "BlockedByClient"
			}
			if _, e = c.sendTo(ctx, m.SessionID, follow, params); e != nil {
				return e
			}
		}
		if m.ID != id {
			continue
		}
		if m.Error != nil {
			return errors.New("render_unavailable")
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(m.Result, out)
	}
}

type browserTab struct {
	*cdp
	close func()
}

func (c *Client) withTab(ctx context.Context, hosts []string, run func(*cdp) error) error {
	tab, err := c.openTab(ctx, hosts, 60)
	if err != nil {
		return err
	}
	defer tab.close()
	return run(tab.cdp)
}

func (c *Client) openTab(ctx context.Context, hosts []string, seconds int) (*browserTab, error) {
	var session struct{ ID, ConnectURL, ProjectID string }
	settings := map[string]any{"recordSession": false, "logSession": false, "allowedDomains": hosts}
	finish, err := meter.Begin(ctx, "browserbase.session")
	if err != nil {
		return nil, err
	}
	receipt := v1.MeterEvent{Status: "unknown"}

	if err := c.post(ctx, "/sessions", map[string]any{"timeout": seconds, "keepAlive": false, "browserSettings": settings}, &session); err != nil {
		finish(receipt)
		return nil, err
	}
	started := time.Now()
	if session.ID == "" {
		finish(receipt)
		return nil, errors.New("render_unavailable")
	}
	release := func() {
		done, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err := c.post(done, "/sessions/"+url.PathEscape(session.ID), map[string]string{"status": "REQUEST_RELEASE", "projectId": session.ProjectID}, nil)
		receipt.Units = 1
		receipt.DurationMS = time.Since(started).Milliseconds()
		if err == nil {
			receipt.Status = "measured"
		}
		finish(receipt)
	}
	ws, err := url.Parse(session.ConnectURL)
	if err != nil || ws.Scheme != "wss" || !strings.HasSuffix(ws.Hostname(), ".browserbase.com") {
		release()
		return nil, errors.New("invalid_browser_session")
	}
	conn, _, err := websocket.Dial(ctx, ws.String(), nil)
	if err != nil {
		release()
		return nil, errors.New("render_unavailable")
	}
	closeTab := func() { conn.CloseNow(); release() }
	conn.SetReadLimit(3 << 20)
	dev := cdp{conn: conn, hosts: hosts}
	var tab struct{ TargetID string }
	var attach struct{ SessionID string }
	if dev.call(ctx, "Target.createTarget", map[string]string{"url": "about:blank"}, &tab) != nil || dev.call(ctx, "Target.attachToTarget", map[string]any{"targetId": tab.TargetID, "flatten": true}, &attach) != nil {
		closeTab()
		return nil, errors.New("render_unavailable")
	}
	dev.session = attach.SessionID
	return &browserTab{&dev, closeTab}, nil
}
func (c *Client) render(ctx context.Context, u *url.URL, hosts []string) (Page, error) {
	var page Page
	err := c.withTab(ctx, hosts, func(dev *cdp) error { var e error; page, e = readRendered(ctx, dev, u); return e })
	return page, err
}
func readRendered(ctx context.Context, dev *cdp, u *url.URL) (Page, error) {
	if dev.call(ctx, "Fetch.enable", map[string]any{}, nil) != nil || dev.call(ctx, "Page.navigate", map[string]string{"url": u.String()}, nil) != nil {
		return Page{}, errors.New("render_unavailable")
	}
	const expr = `(() => {
		const html = document.documentElement?.outerHTML || "";
		return {url: location.href, html: html.slice(0, 950000), truncated: html.length > 950000,
			ready: document.readyState, status: performance.getEntriesByType("navigation")[0]?.responseStatus};
	})()`
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	var last Page
	var stable time.Time
	for {
		select {
		case <-ctx.Done():
			return Page{}, errors.New("render_timeout")
		case <-ticker.C:
		}
		var result struct {
			Result struct {
				Value struct {
					URL, HTML, Ready string
					Status           int
					Truncated        bool
				}
			}
		}
		if dev.call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &result) != nil {
			return Page{}, errors.New("render_unavailable")
		}
		v := result.Result.Value
		if v.URL == "about:blank" || v.Ready == "loading" {
			continue
		}
		final, e := url.Parse(v.URL)
		if e != nil || !strings.EqualFold(final.Hostname(), u.Hostname()) || (final.Scheme != "https" && final.Scheme != "http") {
			return Page{}, errURL
		}
		if v.Status != 0 {
			if err := pageStatus(v.Status); err != nil {
				return Page{}, err
			}
		}
		text, dynamic := extract(v.HTML, final)
		page := clipped(v.URL, text)
		page.SourceIncomplete = page.SourceIncomplete || v.Truncated
		page.Truncated = page.Truncated || v.Truncated
		if page != last {
			stable = time.Now()
		}
		if page.Text != "" && page == last && (!dynamic || (v.Ready == "complete" && time.Since(stable) > 2*time.Second && !strings.Contains(strings.ToLower(page.Text), "loading"))) {
			return page, nil
		}
		last = page
	}
}
