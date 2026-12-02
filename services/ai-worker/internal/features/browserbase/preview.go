package browserbase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/net/html"
	"lolo.local/ai-worker/internal/features/publicweb"
	v1 "lolo.local/contracts/v1"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Preview struct {
	Controls        []string `json:"visible_controls"`
	HostingWarnings []string `json:"hosting_warnings,omitempty"`
	Errors          []string `json:"browser_errors"`
	Text            string   `json:"visible_text"`
	Screenshot      string   `json:"-"`
}

func previewHosts(ctx context.Context, source string) []string {
	hosts := []string{"botbin.net", "files.botbin.net"}
	seen := map[string]bool{"botbin.net": true, "files.botbin.net": true}
	tok := html.NewTokenizer(strings.NewReader(source))
	for len(hosts) < 24 {
		kind := tok.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		t := tok.Token()
		for _, a := range t.Attr {
			if a.Key != "src" && (t.Data != "link" || a.Key != "href") {
				continue
			}
			u, e := url.Parse(a.Val)
			if e != nil || u.Scheme != "https" || seen[u.Hostname()] {
				continue
			}
			if _, e = publicweb.Validate(ctx, a.Val); e == nil {
				seen[u.Hostname()] = true
				hosts = append(hosts, u.Hostname())
			}
		}
	}
	return hosts
}
func (c *Client) Preview(ctx context.Context, viewer, source, viewport, control string) (Preview, error) {
	var p Preview
	if !v1.PageURL(viewer) {
		return p, errURL
	}
	width, height := 1280, 800
	if viewport == "mobile" {
		width, height = 390, 844
	} else if viewport != "desktop" {
		return p, errors.New("invalid_viewport")
	}
	idx := -1
	if control != "" {
		n, e := strconv.Atoi(control)
		if e != nil || n < 1 || n > 50 {
			return p, errors.New("invalid_control")
		}
		idx = n - 1
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	raw := "https://files.botbin.net/sites/" + strings.TrimPrefix(viewer, "https://botbin.net/site/")
	hosts := previewHosts(ctx, source)
	e := c.withTab(ctx, hosts, func(d *cdp) error {
		outer := d.session
		d.frames = map[string]string{}
		d.requests = map[string]string{}
		d.preview = &p
		if e := d.call(ctx, "Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}, nil); e != nil {
			return e
		}
		if e := d.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": viewport == "mobile"}, nil); e != nil {
			return e
		}
		for _, m := range []string{"Fetch.enable", "Runtime.enable", "Network.enable", "Page.enable"} {
			if e := d.call(ctx, m, map[string]any{}, nil); e != nil {
				return e
			}
		}
		navigate := func(target, condition string) error {
			if e := d.call(ctx, "Page.navigate", map[string]string{"url": target}, nil); e != nil {
				return e
			}
			for {
				var out struct{ Result struct{ Value bool } }
				if e := d.call(ctx, "Runtime.evaluate", map[string]any{"expression": condition, "returnByValue": true}, &out); e != nil {
					return e
				}
				if out.Result.Value {
					return nil
				}
				select {
				case <-ctx.Done():
					return errors.New("preview_timeout")
				case <-time.After(150 * time.Millisecond):
				}
			}
		}
		quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
		if e := navigate(viewer, "location.href==="+quote(viewer)+" && document.querySelector('iframe[sandbox]')?.src==="+quote(raw)); e != nil {
			return e
		}
		contextID, e := d.viewerFrame(ctx, outer, raw)
		if e != nil {
			return e
		}
		const controls = "Array.from(document.querySelectorAll('button,input[type=button],input[type=submit],select,summary,[role=button]')).filter(e=>!e.disabled && e.getClientRects().length).slice(0,50)"
		eval := func(expr string, out any) error {
			return d.call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "contextId": contextID, "awaitPromise": true, "returnByValue": true}, out)
		}
		var ready struct{ Result struct{ Value bool } }
		for !ready.Result.Value {
			if e := eval("document.readyState==='complete' && !!document.body", &ready); e != nil {
				return e
			}
			if !ready.Result.Value {
				select {
				case <-ctx.Done():
					return errors.New("preview_frame_timeout")
				case <-time.After(100 * time.Millisecond):
				}
			}
		}
		if idx >= 0 {
			var point struct{ Result struct{ Value []float64 } }
			if e := eval(fmt.Sprintf("(()=>{const el=%s[%d];if(!el)return [];el.scrollIntoView({block:'center'});const r=el.getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()", controls, idx), &point); e != nil || len(point.Result.Value) != 2 {
				return errors.New("control_unavailable")
			}
			for _, event := range []string{"mousePressed", "mouseReleased"} {
				if e := d.call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": event, "x": point.Result.Value[0], "y": point.Result.Value[1], "button": "left", "clickCount": 1}, nil); e != nil {
					return e
				}
			}
		}
		if e := eval("new Promise(r=>requestAnimationFrame(()=>setTimeout(r,220)))", nil); e != nil {
			return e
		}
		var observed struct {
			Result struct {
				Value struct {
					Text, URL                string
					Controls, HostingScripts []string
				}
			}
		}
		if e := eval("({url:location.href,hostingScripts:Array.from(document.querySelectorAll('script[data-cf-beacon][src]'),s=>s.src),text:document.body.innerText.slice(0,1800),controls:"+controls+".map((e,i)=>(i+1)+'. '+(e.innerText||e.value||e.getAttribute('aria-label')||e.tagName).slice(0,90))})", &observed); e != nil {
			return e
		}
		if observed.Result.Value.URL != raw {
			return errors.New("preview_navigated_away")
		}
		p.Text = observed.Result.Value.Text
		p.Controls = observed.Result.Value.Controls
		d.session = outer
		var snap struct{ Data string }
		if e := d.call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 65}, &snap); e != nil || len(snap.Data) < 64 {
			return errors.New("preview_screenshot_unavailable")
		}
		// Cloudflare adds analytics to the served page. Keep blocked edge telemetry
		// visible in the report without rejecting a working authored document.
		issues := p.Errors
		p.Errors = nil
		for _, issue := range issues {
			hosting := false
			for _, script := range observed.Result.Value.HostingScripts {
				u, e := url.Parse(script)
				if e == nil && u.Hostname() == "static.cloudflareinsights.com" && !strings.Contains(source, u.Hostname()) && strings.HasSuffix(issue, " "+u.Hostname()+u.EscapedPath()) {
					hosting = true
					break
				}
			}
			if hosting {
				p.HostingWarnings = append(p.HostingWarnings, issue)
			} else {
				p.Errors = append(p.Errors, issue)
			}
		}
		p.Screenshot = snap.Data
		return nil
	})
	return p, e
}

// Chromium can put the opaque-origin frame in its own renderer process.
// Keep input and script inspection inside the frame and capture the outer viewer.
func (d *cdp) viewerFrame(ctx context.Context, outer, raw string) (int, error) {
	type frame struct{ ID, URL string }
	type tree struct {
		Frame       frame
		ChildFrames []tree
	}
	world := func(f frame) int {
		if f.URL != raw {
			return 0
		}
		var w struct{ ExecutionContextID int }
		if e := d.call(ctx, "Page.createIsolatedWorld", map[string]string{"frameId": f.ID, "worldName": "Lolo preview"}, &w); e != nil {
			return 0
		}
		return w.ExecutionContextID
	}
	for ctx.Err() == nil {
		// A frame can move to another renderer while navigating. Inspect the live
		// frame tree of each attached session instead of assuming its target ID.
		sessions := []string{outer}
		for _, child := range d.frames {
			sessions = append(sessions, child)
		}
		for _, session := range sessions {
			d.session = session
			var doc struct{ FrameTree tree }
			if e := d.call(ctx, "Page.getFrameTree", map[string]any{}, &doc); e != nil {
				continue
			}
			if n := world(doc.FrameTree.Frame); n != 0 {
				return n, nil
			}
			for _, child := range doc.FrameTree.ChildFrames {
				if n := world(child.Frame); n != 0 {
					return n, nil
				}
			}
		}
		d.session = outer
		var targets struct {
			TargetInfos []struct{ TargetID, URL, Type string }
		}
		if e := d.call(ctx, "Target.getTargets", map[string]any{}, &targets); e == nil {
			for _, t := range targets.TargetInfos {
				if t.Type != "iframe" || t.URL != raw || d.frames[t.TargetID] != "" {
					continue
				}
				var child struct{ SessionID string }
				if d.call(ctx, "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true}, &child) == nil && child.SessionID != "" {
					d.frames[t.TargetID] = child.SessionID
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(150 * time.Millisecond):
		}
	}
	return 0, errors.New("viewer_frame_unavailable")
}
