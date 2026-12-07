package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/citations"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/features/imaging"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

type fixtureGIF struct{ t *testing.T }

const gifReceipt = "https://files.botbin.net/fixture-result.gif"

func (u fixtureGIF) UploadImage(_ context.Context, f imaging.File) (string, error) {
	if f.MIME != "image/gif" || !bytes.HasPrefix(f.Data, []byte("GIF89a")) {
		u.t.Fatal("wrong GIF supplied for upload")
	}
	return gifReceipt, nil
}

func TestArchivedImageToGIF(t *testing.T) {
	const source = "https://art.example.org/rainbow-cape.png"
	var pngFile bytes.Buffer
	if err := png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var edits, rounds, lookups, receipts int
	sock := filepath.Join(t.TempDir(), "gate")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	gw := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		_ = json.NewDecoder(r.Body).Decode(&c)
		out := v1.ToolResult{Status: "ok"}
		switch c.Phase {
		case "execute":
			if c.ProgressSubject != "BBB image" || bytes.Contains(c.Arguments, []byte("progress_subject")) {
				t.Error("history progress metadata was lost or passed as an execution argument")
			}
			lookups++
			out.Data = map[string]any{"excerpts": []v1.Line{{MessageID: "archive-1", Speaker: "Julia", Person: "j", Text: "BBB in its rainbow cape " + source}}}
		case "finish":
			if c.Name == toolspec.Image.Name && c.Status == "ok" && c.Detail == gifReceipt {
				receipts++
			}
		case "authorize":
			if c.ProgressSubject != "gif" {
				t.Error("image progress subject was lost")
			}
		default:
			t.Errorf("unexpected phase %s", c.Phase)
		}
		_ = json.NewEncoder(w).Encode(out)
	})}
	go gw.Serve(l)
	defer gw.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/images/edits" {
			edits++
			f, _, err := r.FormFile("image")
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			if !bytes.Equal(b, pngFile.Bytes()) || r.FormValue("output_format") != "gif" {
				t.Error("wrong source or output format at edit endpoint")
			}
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString([]byte("GIF89a00"))}}})
			return
		}
		rounds++
		req, _ := io.ReadAll(r.Body)
		var output any
		switch rounds {
		case 1, 2:
			name := toolspec.History.Name
			args := map[string]string{"scope": "channel", "keywords": "BBB", "speaker": "", "zone": "", "from": "", "through": "", "offset": "", "view": "newest", "progress_subject": "BBB image"}
			if rounds == 2 {
				if !bytes.Contains(req, []byte("Julia")) || !bytes.Contains(req, []byte(source)) {
					t.Error("model lost history result")
				}
				name = toolspec.Image.Name
				args = map[string]string{"source": source, "prompt": "Animate the rainbow cape.", "size": "default", "format": "gif", "model": "default", "quality": "medium", "background": "auto", "frames": "default", "frame_ms": "default", "progress_subject": "gif"}
			}
			raw, _ := json.Marshal(args)
			output = map[string]any{"type": "function_call", "name": name, "call_id": name, "arguments": string(raw)}
		case 3:
			output = map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": "{\"answer\":\"" + gifReceipt + "\",\"summary\":\"Done\"}"}}}
		default:
			t.Error("unexpected model round")
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}})
	}))
	defer api.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), images: fixtureGIF{t}, tools: unixhttp.New(sock),
		fetchFile: func(_ context.Context, url string, _ int64) (publicweb.File, error) {
			if url != source {
				t.Fatalf("fetched %s", url)
			}
			return publicweb.File{Bytes: pngFile.Bytes(), Type: "image/png"}, nil
		}}
	grants := toolspec.Grants{toolspec.History.Name: {"channel"}, toolspec.Image.Name: {"edit"}}
	q := v1.Request{ID: "replay", Channel: "#robots", ChannelContext: true, Ask: v1.Line{Speaker: "Morgan", Person: "m", Text: "Lolo nice can you use the BBB image and make it a gif"}, ToolAccess: &grants}
	reply := g.Generate(t.Context(), q)
	if reply.Failure != "" || !strings.Contains(reply.Answer, gifReceipt) || edits != 1 || lookups != 1 || receipts != 1 {
		t.Fatal(reply, edits, lookups, receipts)
	}
}

func TestGameAndChildCanUseSelectedFile(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	files := new(artifacts.Set)
	h, err := files.Put(artifacts.File{Data: buf.Bytes(), MIME: "image/png", Name: "art.png"})
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := files.Put(artifacts.File{Data: []byte("other"), Name: "other.txt", MIME: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	child := files.Selected("Check the image (" + h + ").")
	ctx := context.WithValue(t.Context(), filesKey{}, child)
	g := Generator{run: &agentExecution{depth: 1}}
	if !g.canReadSource(ctx, v1.Request{}, h) || g.canReadSource(ctx, v1.Request{}, hidden) {
		t.Fatal("child file exposure")
	}
	d, err := g.readDocument(ctx, h)
	if err != nil || !bytes.Equal(d.Data, buf.Bytes()) {
		t.Fatal(err)
	}
	gameArgs, _ := json.Marshal(map[string]string{"images": h})
	imgs, r := g.gameImages(ctx, v1.Request{}, gameArgs)
	if r.Status != "ok" || len(imgs) != 1 || !bytes.Equal(imgs[0], buf.Bytes()) {
		t.Fatal(r)
	}
	const old = "https://art.example.org/expired.png"
	g = Generator{fetchFile: func(context.Context, string, int64) (publicweb.File, error) {
		return publicweb.File{}, errors.New("source returned 404")
	}}
	gameArgs, _ = json.Marshal(map[string]string{"images": old})
	imgs, r = g.gameImages(t.Context(), v1.Request{History: []v1.Line{{Speaker: "Julia", Text: old}}}, gameArgs)
	if len(imgs) != 0 || r.Status != "game_image_fetch_failed" || r.Data != "source returned 404" {
		t.Fatal(r)
	}
}

type fileReceiptFixture struct {
	fixtureGIF
	data []byte
}

func (f *fileReceiptFixture) UploadFile(_ context.Context, name, mime string, data []byte) (string, error) {
	if name != "combined.json" || mime != "application/json" || string(data) != "[1, 2]" {
		f.t.Fatalf("wrong published document: %q %q %s", name, mime, data)
	}
	f.data = data
	return "https://botbin.net/paste/Abcdef123456", nil
}

func TestInstalledArchiveFileMergeAndPublish(t *testing.T) {
	venv := os.Getenv("LOLO_TEST_VENV")
	if venv == "" {
		t.Skip("requires installed file sandbox")
	}
	const first = "https://data.example.org/a.json"
	const second = "https://data.example.org/b.json"
	upload := &fileReceiptFixture{fixtureGIF: fixtureGIF{t}}
	g := Generator{venv: venv, images: upload, fetchFile: func(_ context.Context, ref string, _ int64) (publicweb.File, error) {
		data, ok := map[string]string{first: "[1]", second: "[2]"}[ref]
		if !ok {
			t.Fatalf("unexpected fetch %s", ref)
		}
		return publicweb.File{Bytes: []byte(data), Type: "application/json", Path: "data.json"}, nil
	}}
	grants := toolspec.Policy{}.Grants("normal")
	q := v1.Request{ChannelContext: true, Ask: v1.Line{Speaker: "A", Text: "Merge those lists and publish the result"}, ToolAccess: &grants}
	recordToolContext(&q, toolspec.History.Name, outcome{result: v1.ToolResult{Status: "ok", Data: map[string]any{"excerpts": []v1.Line{{MessageID: "a", Speaker: "J", Text: first}, {MessageID: "b", Speaker: "K", Text: second}}}}}, citations.Set{})
	ctx := context.WithValue(t.Context(), filesKey{}, new(artifacts.Set))
	step := func(op, ref, name, code string) outcome {
		t.Helper()
		r, err := g.workFile(ctx, q, map[string]*string{"action": &op, "source": &ref, "name": &name, "code": &code}, func(op, _ string) error {
			if !grants.Has(toolspec.Files.Name, op) {
				return errors.New("not_permitted")
			}
			return nil
		})
		if err != nil {
			t.Fatal(op, err)
		}
		return r
	}
	handle := func(o outcome) string { return o.result.Data.(map[string]any)["handle"].(string) }
	a := handle(step("import", first, "", ""))
	b := handle(step("import", second, "", ""))
	code := "import json,pathlib\nroot=pathlib.Path('/inputs')\na=json.loads((root/'source').read_bytes());b=json.loads((root/'source2').read_bytes())\npathlib.Path('/outputs/result').write_text(json.dumps(a+b))"
	h := handle(step("generate", a+" "+b, "combined.json", code))
	result := step("publish", h, "", "")
	if result.detail != "https://botbin.net/paste/Abcdef123456" || len(upload.data) == 0 {
		t.Fatal(result)
	}
}

func TestArchivedLinkCanBeSharedWithoutCreatingACitation(t *testing.T) {
	const u = "https://files.botbin.net/older.png"
	body, _ := json.Marshal(map[string]any{"answer": "The original is " + u, "summary": u, "source_urls": []string{u}, "show_sources": true})
	raw, _ := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": string(body)}}}}})
	var resp responses.Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	var reply v1.Reply
	readAnswer(&reply, &resp, nil, nil, u)
	if !strings.Contains(reply.Answer, u) || len(reply.SourceURLs) > 0 || reply.PasteURL != "" {
		t.Fatal(reply)
	}
}
