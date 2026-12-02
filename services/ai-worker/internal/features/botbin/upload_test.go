package botbin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPasteContract(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" || r.FormValue("retention") != "24h" {
			t.Error("bad upload")
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		if h.Filename != "lolo.py" || h.Header.Get("Content-Type") != "text/x-python" || string(b) != "print(42)\n" {
			t.Error("wrong file")
		}
		io.WriteString(w, "{\"viewer_url\":\"https://botbin.net/p/ok\"}")
	}))
	defer srv.Close()
	c := New("fixture")
	c.endpoint = srv.URL
	if link, err := c.Upload(context.Background(), "\x60\x60\x60python\nprint(42)\n\x60\x60\x60"); err != nil || link != "https://botbin.net/p/ok" {
		t.Fatal(link, err)
	}
}
