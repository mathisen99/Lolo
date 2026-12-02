package suno

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lolo.local/ai-worker/internal/features/publicweb"
)

func TestCreationArguments(t *testing.T) {
	const id = "c21d9153-5dfb-4170-aa25-4bf7bd5875cb"
	provider := callFunc(func(_ context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
		if p.Name != "account-usage" {
			t.Fatal(p.Name)
		}
		return &mcp.CallToolResult{StructuredContent: map[string]any{
			"allowed_models": []string{"v6-mini", "v7-wild", "v6.2", "v6.10", "v6"},
		}}, nil
	})
	custom := Song{Style: "folk", Lyrics: "Sail home", VocalGender: "female", Exclude: "accordion", MaxMode: true, Controls: map[string]any{"weirdness": 0.0, "variety": 0}}
	reference := Song{SourceURL: "https://suno.com/song/" + id, Description: "Change the second verse and preserve the rest."}
	midi := Song{SourceURL: "https://example.com/song.mid", Description: "Play the melody as synthwave."}
	ctx := WithSourceUploads(t.Context())
	ctx.Value(sourceKey{}).(map[string]preparedSource)[midi.SourceURL] = preparedSource{id: "uploaded-score", midi: true}

	for _, test := range []struct {
		song Song
		want map[string]any
	}{
		{custom, map[string]any{"model": "v6.10", "style": "folk", "lyrics": "Sail home", "instrumental": false, "vocal_gender": "female", "negative_style": "accordion", "max_mode": true, "controls": custom.Controls}},
		{reference, map[string]any{"model": "v6.10", "description": reference.Description, "reference_audio_ids": []string{id}}},
		{midi, map[string]any{"model": "v6-wild", "description": midi.Description, "midi_upload_id": "uploaded-score"}},
	} {
		if !test.song.Valid() {
			t.Fatal(test.song)
		}
		test.want["idempotency_key"] = "lolo:fixture"
		got, err := creationArgs(ctx, provider, "fixture", test.song)
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Fatalf("got %v, %v, want %v", got, err, test.want)
		}
	}
}

func TestMIDIUploadUsesSignedFieldsAndCompletes(t *testing.T) {
	data := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00\x0c\x00\x90\x3c\x40\x60\x80\x3c\x40\x00\xff\x2f\x00")
	file, err := identifySource(publicweb.File{Bytes: data, Path: "/melody.mid"})
	if err != nil || file.media != "audio/midi" {
		t.Fatal(file.media, err)
	}
	const target = "https://upload.example.com/"
	var sent bool
	provider := callFunc(func(_ context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
		switch p.Name {
		case "midi-upload-create":
			return &mcp.CallToolResult{StructuredContent: map[string]any{"midi_upload_id": "upload", "upload_url": target, "upload_fields": map[string]string{"key": "signed-key"}}}, nil
		case "midi-upload-complete":
			if !sent || p.Arguments.(map[string]any)["id"] != "upload" {
				t.Fatal(sent, p.Arguments)
			}
			return &mcp.CallToolResult{StructuredContent: map[string]any{"midi_upload_id": "finished"}}, nil
		default:
			t.Fatal(p.Name)
			return nil, nil
		}
	})
	result, err := uploadMIDI(t.Context(), provider, file, func(_ context.Context, method, url, media string, body io.Reader) error {
		if method != http.MethodPost || url != target {
			t.Fatal(method, url)
		}
		_, params, err := mime.ParseMediaType(media)
		if err != nil {
			t.Fatal(err)
		}
		form := multipart.NewReader(body, params["boundary"])
		part, err := form.NextPart()
		if err != nil || part.FormName() != "key" {
			t.Fatal(part, err)
		}
		key, err := io.ReadAll(part)
		if err != nil || string(key) != "signed-key" {
			t.Fatal(string(key), err)
		}
		part, err = form.NextPart()
		if err != nil || part.FormName() != "file" || part.FileName() != "score.mid" {
			t.Fatal(part, err)
		}
		actual, err := io.ReadAll(part)
		if err != nil || !bytes.Equal(data, actual) {
			t.Fatal(actual, err)
		}
		sent = true
		return nil
	})
	if err != nil || result != "finished" {
		t.Fatal(result, err)
	}
}

func TestAudioUploadWaitsForReference(t *testing.T) {
	const id = "c21d9153-5dfb-4170-aa25-4bf7bd5875cb"
	const target = "https://upload.example.com/file"
	file := songSource{data: []byte("ID3 fixture"), name: "voice.mp3", media: "audio/mpeg"}
	var sent, completed bool
	provider := callFunc(func(_ context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
		args := p.Arguments.(map[string]any)
		switch p.Name {
		case "audio-upload-create":
			if args["title"] != file.name {
				t.Fatal(args)
			}
			return &mcp.CallToolResult{StructuredContent: map[string]any{"id": id, "upload_url": target}}, nil
		case "audio-upload-complete":
			if !sent || args["id"] != id {
				t.Fatal(args, sent)
			}
			completed = true
			return &mcp.CallToolResult{StructuredContent: clip{ID: id, Status: "queued"}}, nil
		case "audio-wait":
			if !completed || args["id"] != id || args["until"] != "complete" {
				t.Fatal(args, completed)
			}
			return &mcp.CallToolResult{StructuredContent: clip{ID: id, Status: "complete"}}, nil
		default:
			t.Fatal(p.Name)
			return nil, nil
		}
	})
	got, err := uploadAudio(t.Context(), provider, file, func(_ context.Context, method, url, media string, body io.Reader) error {
		data, err := io.ReadAll(body)
		if err != nil || method != http.MethodPut || url != target || media != file.media || !bytes.Equal(data, file.data) {
			t.Fatal(method, url, media, data, err)
		}
		sent = true
		return nil
	})
	if err != nil || got != id {
		t.Fatal(got, err)
	}
}
