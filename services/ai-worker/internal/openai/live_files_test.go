package openai

import (
	"context"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/ai-worker/internal/features/transcript"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"os"
	"strings"
	"testing"
)

func TestInstalledSharedFilePipeline(t *testing.T) {
	if os.Getenv("LOLO_CHECK_FILE_PUBLISH") != "1" {
		t.Skip("requires disposable Botbin publications")
	}
	ctx := context.WithValue(t.Context(), filesKey{}, new(artifacts.Set))
	u := botbin.New(os.Getenv("BOTBIN_TOKEN"))
	g := Generator{venv: os.Getenv("LOLO_TEST_VENV"), images: u}
	src := "WEBVTT\n\n00:00:01.000 --> 00:00:05.000\nfirst line\n\n00:00:06.000 --> 00:00:08.000\nsecond line\n"
	link, e := u.UploadFile(ctx, "captions.txt", "text/plain", []byte(src))
	if e != nil {
		t.Fatal(e)
	}
	raw := "https://files.botbin.net/" + strings.TrimPrefix(link, "https://botbin.net/paste/") + ".txt"
	r, e := transcript.Read(ctx, raw, "", false)
	if e != nil || len(r.Cues) != 2 {
		t.Fatal(e, len(r.Cues))
	}
	grants := toolspec.Policy{}.Grants("normal")
	q := v1.Request{Ask: v1.Line{Text: "Convert " + raw + " to a CSV."}, ToolAccess: &grants}
	step := func(op, src, name, code string) outcome {
		t.Helper()
		o, e := g.workFile(ctx, q, map[string]*string{"action": &op, "source": &src, "name": &name, "code": &code}, func(op, _ string) error { return nil })
		if e != nil {
			t.Fatal(op, e)
		}
		return o
	}
	handle := func(o outcome) string { return o.result.Data.(map[string]any)["handle"].(string) }
	in := handle(step("import", raw, "", ""))
	out := handle(step("generate", in, "lines.csv", "from pathlib import Path\nb=Path('/inputs/source').read_text()\nPath('/outputs/result').write_text('lines\\n'+str(len(b.splitlines()))+'\\n')"))
	o := step("publish", out, "", "")
	if !v1.ViewerURL(o.detail) {
		t.Fatal("missing receipt")
	}
	body, e := publicweb.FetchHTTPS(ctx, "https://files.botbin.net/"+strings.TrimPrefix(o.detail, "https://botbin.net/paste/")+".csv", 100)
	if e != nil || !strings.HasPrefix(string(body.Bytes), "lines\n") {
		t.Fatal(e, string(body.Bytes))
	}
}

func TestPublicVideoTranscript(t *testing.T) {
	url := os.Getenv("LOLO_TEST_CAPTION_URL")
	if url == "" {
		t.Skip("requires a public video with captions")
	}
	g := Generator{browser: browserbase.New(os.Getenv("BROWSERBASE_API_KEY"))}
	empty := ""
	end := "60"
	r, e := g.readTranscript(t.Context(), v1.Request{}, map[string]*string{"source": &url, "language": &empty, "start": &empty, "end": &end, "find": &empty, "cursor": &empty}, func(string, string) error { return nil })
	if e != nil && e.Error() == "video_requires_account_or_confirmation" {
		t.Skip("YouTube requires sign-in for this viewer")
	}
	if e != nil {
		t.Fatal(e)
	}
	if r.result.Count == 0 {
		t.Fatal("empty first minute")
	}
	t.Logf("%d verified cues in first minute", r.result.Count)
}
