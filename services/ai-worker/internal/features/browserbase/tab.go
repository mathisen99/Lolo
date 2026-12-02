package browserbase

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Tab belongs to one agent turn. Its actions run in model call order.
type Tab struct {
	browser *browserTab
	entry   *url.URL
}

func (t *Tab) Close() {
	if t.browser != nil {
		t.browser.close()
		t.browser = nil
		t.entry = nil
	}
}

type TabView struct {
	URL          string   `json:"url"`
	Title        string   `json:"title,omitempty"`
	Text         string   `json:"viewport_text,omitempty"`
	Links        []string `json:"visible_links,omitempty"`
	Sections     []string `json:"expandable_sections,omitempty"`
	OmittedHosts []string `json:"omitted_asset_hosts,omitempty"`
	ScrollY      int      `json:"scroll_y"`
}

type frame struct{ ID, URL, URLFragment, LoaderID, UnreachableURL string }

func (d *cdp) frame(ctx context.Context) (frame, error) {
	var tree struct{ FrameTree struct{ Frame frame } }
	err := d.call(ctx, "Page.getFrameTree", map[string]any{}, &tree)
	return tree.FrameTree.Frame, err
}

var errTab = errors.New("browser_tab_unavailable")
var errTarget = errors.New("invalid_tab_target")

func (c *Client) UseTab(ctx context.Context, t *Tab, raw, mode, target string, auth Authorize) (TabView, []byte, error) {
	var empty TabView
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if raw == "" {
		if t.entry == nil {
			return empty, nil, errors.New("browser_tab_needs_url")
		}
		raw = t.entry.String()
	}
	switch mode {
	case "inspect", "pdf":
		if target != "" {
			return empty, nil, errTarget
		}
	case "screenshot":
		if target != "" && target != "viewport" && target != "full" {
			return empty, nil, errTarget
		}
	case "scroll":
		if target != "up" && target != "down" && target != "top" && target != "bottom" {
			return empty, nil, errTarget
		}
	case "expand":
		if strings.TrimSpace(target) == "" || len(target) > 300 {
			return empty, nil, errTarget
		}
	default:
		return empty, nil, errTarget
	}
	u, err := public(ctx, raw)
	if err != nil {
		return empty, nil, err
	}
	if err = auth("rendered", raw); err != nil {
		return empty, nil, err
	}
	hosts := allowedHosts(ctx, u)
	needsHosts := t.browser != nil && slices.ContainsFunc(hosts, func(host string) bool { return !slices.Contains(t.browser.hosts, host) })
	if t.entry == nil || !strings.EqualFold(t.entry.Host, u.Host) || t.entry.Scheme != u.Scheme || needsHosts {
		t.Close()
		t.browser, err = c.openTab(ctx, hosts, 180)
		if err != nil {
			return empty, nil, err
		}
		if err := t.browser.prepare(ctx); err != nil {
			t.Close()
			return empty, nil, errTab
		}
	}
	dev := t.browser.cdp
	expectedLoader := ""
	if t.entry == nil || t.entry.String() != raw {
		dev.omittedHosts = nil
		var nav struct {
			ErrorText, LoaderID string
			IsDownload          bool
		}
		if dev.call(ctx, "Page.navigate", map[string]string{"url": raw}, &nav) != nil || nav.ErrorText != "" || nav.IsDownload {
			t.Close()
			return empty, nil, errors.New("page_navigation_failed")
		}
		expectedLoader = nav.LoaderID
		t.entry = u
	}
	view, doc, err := dev.tabView(ctx, u, expectedLoader)
	if err != nil {
		t.Close()
		return empty, nil, err
	}
	var data []byte
	switch mode {
	case "expand", "scroll":
		args, _ := json.Marshal([]string{mode, target})
		var changed bool
		err = dev.evaluateTab(ctx, doc, tabMove+"(..."+string(args)+")", &changed)
		if err == nil && !changed {
			return empty, nil, errors.New("section_not_found_or_ambiguous")
		}
		if err == nil {
			view, _, err = dev.tabView(ctx, u, doc.LoaderID)
		}
	case "screenshot", "pdf":
		data, err = dev.export(ctx, mode, target)
		if err == nil {
			var after frame
			after, err = dev.frame(ctx)
			if err == nil && after != doc {
				err = errors.New("page_changed_during_capture")
			}
		}
	}
	if err != nil {
		if !errors.Is(err, errCaptureSize) {
			t.Close()
		}
		return empty, nil, err
	}
	view.OmittedHosts = slices.Clone(dev.omittedHosts)
	return view, data, nil
}

func (d *cdp) prepare(ctx context.Context) error {
	f, err := d.frame(ctx)
	if err != nil || f.ID == "" {
		return errTab
	}
	d.mainFrame = f.ID
	d.conn.SetReadLimit(12 << 20)
	for _, method := range []string{"Fetch.enable", "Network.enable"} {
		if err := d.call(ctx, method, map[string]any{}, nil); err != nil {
			return err
		}
	}
	if err := d.call(ctx, "Network.setBypassServiceWorker", map[string]bool{"bypass": true}, nil); err != nil {
		return err
	}
	return d.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false}, nil)
}

// The isolated world reads the DOM using native APIs even on pages that redefine them.
func (d *cdp) evaluateTab(ctx context.Context, f frame, expression string, out any) error {
	var world struct{ ExecutionContextID int }
	if d.call(ctx, "Page.createIsolatedWorld", map[string]string{"frameId": f.ID, "worldName": "lolo-reader"}, &world) != nil {
		return errTab
	}
	var result struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails json.RawMessage
	}
	if d.call(ctx, "Runtime.evaluate", map[string]any{"contextId": world.ExecutionContextID, "expression": expression, "returnByValue": true}, &result) != nil || len(result.ExceptionDetails) > 0 || json.Unmarshal(result.Result.Value, out) != nil {
		return errTab
	}
	return nil
}

func (d *cdp) tabView(ctx context.Context, u *url.URL, expectedLoader string) (TabView, frame, error) {
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		f, err := d.frame(ctx)
		if err != nil {
			return TabView{}, f, errTab
		}
		if f.UnreachableURL != "" {
			return TabView{}, f, errors.New("page_navigation_failed")
		}
		if f.URL != "about:blank" && f.LoaderID != "" && d.documentLoader == f.LoaderID && (expectedLoader == "" || f.LoaderID == expectedLoader) {
			final, err := public(ctx, f.URL)
			if err != nil || !strings.EqualFold(final.Hostname(), u.Hostname()) {
				return TabView{}, f, errURL
			}
			if err := pageStatus(d.documentStatus); err != nil {
				return TabView{}, f, err
			}
			var state struct {
				Ready bool
				View  TabView
			}
			if err := d.evaluateTab(ctx, f, tabObserve, &state); err != nil {
				return TabView{}, f, err
			}
			if state.Ready {
				state.View.URL = f.URL + f.URLFragment
				return state.View, f, nil
			}
		}
		select {
		case <-ctx.Done():
			return TabView{}, f, errors.New("render_timeout")
		case <-tick.C:
		}
	}
}

const tabMove = `((mode,target) => {
	if (mode === 'scroll') {
		const y = target === 'top' ? 0 : target === 'bottom' ? document.scrollingElement.scrollHeight :
			scrollY + (target === 'up' ? -1 : 1) * innerHeight * .85;
		scrollTo({top:y,behavior:'instant'});
		return true;
	}
	const sections = Array.from(document.querySelectorAll('details > summary')).filter(e => e.innerText.trim().slice(0,250) === target && e.getClientRects().length);
	if (sections.length !== 1) return false;
	sections[0].parentElement.open = true;
	sections[0].scrollIntoView({block:'start',behavior:'instant'});
	return true;
})`

const tabObserve = `(() => {
	if (!document.body || document.readyState !== 'complete') return {ready:false};
	const visible = rect => rect.width > 0 && rect.height > 0 && rect.bottom > 0 && rect.top < innerHeight && rect.right > 0 && rect.left < innerWidth;
	const shown = el => {
		if (getComputedStyle(el).visibility !== 'visible') return false;
		for (let d = el.closest('details:not([open])'); d; d = d.parentElement?.closest('details:not([open])')) {
			if (!d.querySelector(':scope > summary')?.contains(el)) return false;
		}
		return true;
	};
	const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
	const range = document.createRange();
	let text = '', node;
	for (let i=0; i<30000 && text.length<6000 && (node=walker.nextNode()); i++) {
		if (!node.textContent.trim() || node.parentElement.closest('script,style,noscript,template')) continue;
		range.selectNodeContents(node);
		if (visible(range.getBoundingClientRect()) && shown(node.parentElement)) text += node.textContent.trim().slice(0,6000-text.length) + ' ';
	}
	const links = [], sections = [];
	for (const el of document.querySelectorAll('a[href], details > summary')) {
		if (!visible(el.getBoundingClientRect()) || !shown(el)) continue;
		const label = (el.innerText || el.textContent || "").trim().slice(0,250);
		if (el.tagName === 'SUMMARY' && sections.length < 32) sections.push(label);
		else if (el.tagName === 'A' && links.length < 32 && /^https?:$/.test(el.protocol)) links.push(label + ' ' + el.href.slice(0,512));
		if (links.length===32 && sections.length===32) break;
	}
	return {ready:true,view:{title:document.title.slice(0,300),viewport_text:text.trim(),visible_links:links,expandable_sections:sections,scroll_y:Math.round(scrollY)}};
})()`
