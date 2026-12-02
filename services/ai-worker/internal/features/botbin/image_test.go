package botbin

import (
	"context"
	"io"
	"lolo.local/ai-worker/internal/features/imaging"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestImageUploadReturnsRawBytesLink(t *testing.T) {
	src := "\x89PNG\r\n\x1a\n\x00\xff"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, h, e := r.FormFile("file")
		if e != nil {
			t.Error(e)
			return
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		if string(b) != src || h.Filename != "lolo.png" || h.Header.Get("Content-Type") != "image/png" || r.FormValue("retention") != "24h" {
			t.Error("binary upload changed")
		}
		io.WriteString(w, `{"viewer_url":"https://botbin.net/paste/a","raw_url":"https://files.botbin.net/a"}`)
	}))
	defer srv.Close()
	c := New("fixture")
	c.endpoint = srv.URL
	got, e := c.UploadImage(context.Background(), imaging.File{Name: "lolo.png", MIME: "image/png", Data: []byte(src)})
	if e != nil || got != "https://files.botbin.net/a" {
		t.Fatal(got, e)
	}
}
