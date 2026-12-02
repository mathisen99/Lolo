package suno

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"lolo.local/ai-worker/internal/features/publicweb"
)

const (
	maxMIDIBytes  = 256 << 10
	maxAudioBytes = 8 << 20
)

type songSource struct {
	data        []byte
	name, media string
}

type sourceKey struct{}

type preparedSource struct {
	id   string
	midi bool
	err  error
}

// WithSourceUploads reuses a tool's upload result if the same source is requested again.
func WithSourceUploads(ctx context.Context) context.Context {
	return context.WithValue(ctx, sourceKey{}, make(map[string]preparedSource))
}

func prepareSource(ctx context.Context, session caller, raw string) (preparedSource, error) {
	uploads, _ := ctx.Value(sourceKey{}).(map[string]preparedSource)
	if previous, ok := uploads[raw]; ok {
		return previous, previous.err
	}
	file, err := fetchSource(ctx, raw)
	if err != nil {
		return preparedSource{}, err
	}
	source := preparedSource{midi: file.media == "audio/midi"}
	if source.midi {
		source.id, source.err = uploadMIDI(ctx, session, file, publicweb.UploadHTTPS)
	} else {
		source.id, source.err = uploadAudio(ctx, session, file, publicweb.UploadHTTPS)
	}
	if uploads != nil {
		uploads[raw] = source
	}
	return source, source.err
}

func fetchSource(ctx context.Context, raw string) (songSource, error) {
	url, err := publicweb.Parse(raw)
	if err != nil {
		return songSource{}, err
	}
	limit := int64(maxAudioBytes)
	if ext := strings.ToLower(path.Ext(url.Path)); ext == ".mid" || ext == ".midi" {
		limit = maxMIDIBytes
	}
	file, err := publicweb.FetchHTTPS(ctx, raw, limit)
	if err != nil {
		return songSource{}, err
	}
	return identifySource(file)
}

func identifySource(file publicweb.File) (songSource, error) {
	data := file.Bytes
	name := path.Base(file.Path)
	switch {
	case len(data) >= 22 && bytes.HasPrefix(data, []byte("MThd")) && bytes.Equal(data[14:18], []byte("MTrk")):
		if len(data) > maxMIDIBytes {
			return songSource{}, publicweb.ErrTooLarge
		}
		return songSource{data: data, name: "score.mid", media: "audio/midi"}, nil
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WAVE")):
		return songSource{data: data, name: sourceName(name, ".wav"), media: "audio/wav"}, nil
	case bytes.HasPrefix(data, []byte("ID3")) || len(data) >= 4 && data[0] == 0xff && data[1]&0xe0 == 0xe0 && data[1]&0x06 != 0:
		return songSource{data: data, name: sourceName(name, ".mp3"), media: "audio/mpeg"}, nil
	default:
		return songSource{}, errors.New("unsupported_song_source")
	}
}

func sourceName(name, ext string) string {
	if strings.EqualFold(path.Ext(name), ext) && utf8.RuneCountInString(name) <= 256 {
		return name
	}
	return "IRC audio reference" + ext
}

type uploadSession struct {
	ID     string            `json:"id"`
	MIDIID string            `json:"midi_upload_id"`
	URL    string            `json:"upload_url"`
	Fields map[string]string `json:"upload_fields"`
}

func (u uploadSession) midiID() string {
	if u.MIDIID != "" {
		return u.MIDIID
	}
	return u.ID
}

type uploadFile func(context.Context, string, string, string, io.Reader) error

func uploadMIDI(ctx context.Context, session caller, file songSource, send uploadFile) (string, error) {
	started, err := invoke(ctx, session, "midi-upload-create", nil, func(u uploadSession) bool {
		return u.midiID() != "" && u.URL != "" && len(u.Fields) != 0
	})
	if err != nil {
		return "", err
	}
	body, media, err := midiForm(file, started.Fields)
	if err != nil {
		return "", err
	}
	if err := send(ctx, http.MethodPost, started.URL, media, body); err != nil {
		return "", err
	}
	completed, err := invoke(ctx, session, "midi-upload-complete", map[string]any{"id": started.midiID()}, func(u uploadSession) bool {
		return u.midiID() != ""
	})
	if err != nil {
		return "", err
	}
	return completed.midiID(), nil
}

func midiForm(file songSource, fields map[string]string) (*bytes.Buffer, string, error) {
	body := new(bytes.Buffer)
	form := multipart.NewWriter(body)
	for name, value := range fields {
		if name == "file" {
			return nil, "", errors.New("suno_invalid_midi_upload")
		}
		if err := form.WriteField(name, value); err != nil {
			return nil, "", err
		}
	}
	part, err := form.CreateFormFile("file", file.name)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(file.data); err != nil {
		return nil, "", err
	}
	if err := form.Close(); err != nil {
		return nil, "", err
	}
	return body, form.FormDataContentType(), nil
}

func uploadAudio(ctx context.Context, session caller, file songSource, send uploadFile) (string, error) {
	started, err := invoke(ctx, session, "audio-upload-create", map[string]any{"title": file.name}, func(u uploadSession) bool {
		return u.ID != "" && u.URL != ""
	})
	if err != nil {
		return "", err
	}
	if err := send(ctx, http.MethodPut, started.URL, file.media, bytes.NewReader(file.data)); err != nil {
		return "", err
	}
	uploaded, err := call(ctx, session, "audio-upload-complete", map[string]any{"id": started.ID})
	if err != nil {
		return "", err
	}
	if uploaded.ID == "" {
		return "", errors.New("suno_invalid_audio_upload")
	}
	wait, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		switch uploaded.Status {
		case "complete":
			return uploaded.ID, nil
		case "failed", "error":
			return "", errors.New("suno_audio_upload_failed")
		}
		result, err := call(wait, session, "audio-wait", map[string]any{"id": uploaded.ID, "until": "complete"})
		if err != nil {
			return "", err
		}
		for _, candidate := range append(result.Clips, result) {
			if candidate.ID == uploaded.ID {
				uploaded = candidate
			}
		}
		if uploaded.Status == "complete" || uploaded.Status == "failed" || uploaded.Status == "error" {
			continue
		}
		select {
		case <-wait.Done():
			return "", errors.New("suno_audio_upload_processing")
		case <-time.After(2 * time.Second):
		}
	}
}
