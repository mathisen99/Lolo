package browserbase

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"lolo.local/ai-worker/internal/features/transcript"
)

// Read the public watch page's transcript panel in a fresh browser. Use only
// the visible controls and the captions actually returned by the page.
func (c *Client) Captions(ctx context.Context, raw, lang string) (transcript.Result, error) {
	out := transcript.Result{Source: raw}
	id := transcript.VideoID(raw)
	if id == "" || len(lang) > 64 {
		return out, errors.New("invalid_transcript_source")
	}
	target := "https://www.youtube.com/watch?hl=en&v=" + url.QueryEscape(id)
	ctx, cancel := context.WithTimeout(ctx, 23*time.Second)
	defer cancel()
	wanted, _ := json.Marshal(lang)
	const panel = `(language,open) => {
  if(location.hostname!=='www.youtube.com') return {};
  const status=window.ytInitialPlayerResponse?.playabilityStatus?.status || '';
  const nodes=Array.from(document.querySelectorAll('ytd-transcript-segment-renderer,yt-transcript-segment-view-model,transcript-segment-view-model'));
  if(nodes.length){
   const selected=document.querySelector('ytd-transcript-footer-renderer button')?.innerText?.trim()||'';
   let match=!language||selected.toLowerCase()===language.toLowerCase();
   try {if(language && selected)match ||= selected.toLowerCase().startsWith(new Intl.DisplayNames(['en'],{type:'language'}).of(language).toLowerCase())}catch{}
   return {status,language:selected,match,text:nodes.map(n=>n.innerText.trim().replace(/\s+/g,' ')).join('\n').slice(0,500000)};
  }
  const button=Array.from(document.querySelectorAll('button')).find(b=>(b.getAttribute('aria-label')||b.textContent).trim().toLowerCase()==='show transcript');
  if(open && button)button.click();
  else if(open)document.querySelector('ytd-watch-metadata #expand')?.click();
  return {status,offered:!!button};
 }`
	e := c.withTab(ctx, []string{"www.youtube.com", "i.ytimg.com", "www.gstatic.com"}, func(d *cdp) error {
		d.caption = true
		if d.call(ctx, "Fetch.enable", map[string]any{}, nil) != nil || d.call(ctx, "Page.navigate", map[string]string{"url": target}, nil) != nil {
			return errors.New("video_viewer_unavailable")
		}
		offered := false
		failure := "youtube_transcript_panel_unavailable"
		for {
			var result struct {
				Result struct {
					Value struct {
						Status, Text, Language string
						Match, Offered         bool
					}
				}
			}
			expr := "(" + panel + ")(" + string(wanted) + "," + strconv.FormatBool(!offered) + ")"
			if d.call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &result) != nil {
				return errors.New(failure)
			}
			v := result.Result.Value
			switch v.Status {
			case "LOGIN_REQUIRED", "AGE_CHECK_REQUIRED", "CONTENT_CHECK_REQUIRED":
				return errors.New("video_requires_account_or_confirmation")
			case "UNPLAYABLE", "ERROR":
				return errors.New("video_unavailable")
			}
			if v.Offered {
				offered = true
				failure = "youtube_transcript_panel_returned_no_cues"
			}
			if strings.TrimSpace(v.Text) != "" {
				if !v.Match {
					return errors.New("requested_transcript_language_unavailable")
				}
				out.Cues = transcript.Parse(v.Text)
				out.Language = v.Language
				if len(out.Cues) > 0 {
					return nil
				}
			}
			select {
			case <-ctx.Done():
				return errors.New(failure)
			case <-time.After(500 * time.Millisecond):
			}
		}
	})
	return out, e
}
