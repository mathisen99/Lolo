package imaging

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"io"
	"lolo.local/ai-worker/internal/features/attachment"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

type savedImage struct{ file File }

func (s *savedImage) UploadImage(_ context.Context, file File) (string, error) {
	s.file = file
	return "https://files.botbin.net/test", nil
}

func arguments(model, format, size string) map[string]*string {
	values := map[string]string{"model": model, "format": format, "size": size, "background": "auto", "quality": "medium", "frames": "default", "frame_ms": "default"}
	m := map[string]*string{}
	for k, v := range values {
		m[k] = &v
	}
	return m
}
func TestImageEndpoints(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfixture")
	for _, tc := range []struct {
		format, model, size, typ, ext string
		data                          []byte
		edit                          bool
	}{
		{"png", "default", "default", "image/png", "png", png, false},
		{"jpeg", "sunburst", "1536x864", "image/jpeg", "jpg", []byte("\xff\xd8\xffdata"), false},
		{"webp", "flare", "default", "image/webp", "webp", []byte("RIFF0000WEBPVP8 "), true},
		{"gif", "sunburst", "auto", "image/gif", "gif", []byte("GIF89a00"), true},
		{"svg", "sunburst", "default", "image/svg+xml", "svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>`), false},
	} {
		t.Run(tc.format, func(t *testing.T) {
			args := arguments(tc.model, tc.format, tc.size)
			if tc.format == "gif" {
				*args["frames"] = "6"
				*args["frame_ms"] = "140"
			}
			if tc.format == "webp" {
				*args["background"] = "transparent"
			}
			s, err := Resolve(args, DefaultModel, tc.edit)
			if err != nil {
				t.Fatal(err)
			}
			s.SVGAuthor = "gpt-6.2-sol"
			wantModel := DefaultModel
			if tc.model == "sunburst" {
				wantModel = sdk.ImageModelGPTImage2_6Sunburst
			}
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var model, format, size, bg string
				if tc.edit {
					if r.URL.Path != "/images/edits" {
						t.Error(r.URL.Path)
					}
					f, _, err := r.FormFile("image")
					if err != nil {
						t.Error(err)
						return
					}
					defer f.Close()
					b, _ := io.ReadAll(f)
					if !bytes.Equal(b, png) {
						t.Error("wrong source")
					}
					model = r.FormValue("model")
					format = r.FormValue("output_format")
					size = r.FormValue("size")
					bg = r.FormValue("background")
					if s.Frames > 0 && (r.FormValue("frame_count") != strconv.FormatInt(s.Frames, 10) || r.FormValue("frame_duration_ms") != "140") {
						t.Error("GIF timing")
					}
				} else {
					if r.URL.Path != "/images/generations" {
						t.Error(r.URL.Path)
					}
					var p map[string]any
					json.NewDecoder(r.Body).Decode(&p)
					if tc.format == "svg" {
						author, ok := p["svg"].(map[string]any)
						if !ok {
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(400)
							io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"missing_required_parameter","param":"svg.model","message":"An SVG author is required"}}`)
							return
						}
						if author["model"] != s.SVGAuthor {
							t.Error("incorrect SVG author")
						}
					}
					model, _ = p["model"].(string)
					format, _ = p["output_format"].(string)
					size, _ = p["size"].(string)
					bg, _ = p["background"].(string)
					if _, ok := p["frame_count"]; ok {
						t.Error("unexpected GIF controls")
					}
				}
				if model != wantModel || format != tc.format || size != s.Size || bg != s.Background {
					t.Errorf("got %s %s %s %s", model, format, size, bg)
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(tc.data)}}})
			}))
			defer api.Close()
			client := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/"))
			var d *attachment.Document
			if tc.edit {
				d = &attachment.Document{MIME: "image/png", Data: png, Name: "in.png"}
			}
			sink := new(savedImage)
			link, _, err := Make(context.Background(), client, s, "draw", d, sink)
			if err != nil || link == "" || sink.file.MIME != tc.typ || sink.file.Name != "lolo."+tc.ext || !bytes.Equal(tc.data, sink.file.Data) {
				t.Fatal(sink.file.Name, link, err)
			}
		})
	}
}
func TestSettingsBeforeImageReservation(t *testing.T) {
	for _, tc := range []struct {
		k, v, format string
		edit         bool
	}{
		{"model", "other", "png", false}, {"size", "1001x1001", "png", false}, {"size", "16x16", "png", false}, {"background", "transparent", "jpeg", false}, {"frames", "17", "gif", false}, {"frame_ms", "1", "gif", false}, {"frames", "3", "png", false}, {"format", "svg", "svg", true},
	} {
		args := arguments("default", tc.format, "default")
		*args[tc.k] = tc.v
		if _, e := Resolve(args, DefaultModel, tc.edit); e == nil {
			t.Error(tc)
		}
	}
	if _, e := outputFile("webp", []byte("GIF89a00")); e == nil {
		t.Error("accepted mismatched output")
	}
	for _, s := range []string{`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`, `<svg xmlns="http://www.w3.org/2000/svg"><use href="https://example.org"/></svg>`, `<svg xmlns="http://www.w3.org/2000/svg"><style>@import "x";</style></svg>`} {
		if _, e := outputFile("svg", []byte(s)); e == nil {
			t.Error("active SVG")
		}
	}
}
