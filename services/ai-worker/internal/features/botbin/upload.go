package botbin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"lolo.local/ai-worker/internal/features/imaging"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"
)

type Client struct {
	token, endpoint string
	http            *http.Client
}

func New(token string) *Client {
	return &Client{token, "https://botbin.net/upload", &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *Client) Upload(ctx context.Context, answer string) (string, error) {
	doc := pasteDocument(answer)
	return c.upload(ctx, doc.name, doc.media, strings.NewReader(doc.body), false)
}
func (c *Client) UploadFile(ctx context.Context, name, media string, data []byte) (string, error) {
	return c.upload(ctx, name, media, bytes.NewReader(data), false)
}
func (c *Client) UploadImage(ctx context.Context, file imaging.File) (string, error) {
	return c.upload(ctx, file.Name, file.MIME, bytes.NewReader(file.Data), true)
}
func (c *Client) upload(ctx context.Context, name, media string, body io.Reader, raw bool) (string, error) {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": name}))
	header.Set("Content-Type", media)
	f, err := m.CreatePart(header)
	if err != nil {
		return "", err
	}
	size, err := io.Copy(f, body)
	if err != nil {
		return "", err
	}
	if err = m.WriteField("retention", "24h"); err != nil {
		return "", err
	}
	if err = m.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, &b)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", m.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", release.UserAgent)
	req.Header.Set("Accept", "application/json")
	kind := "botbin.paste"
	if raw {
		kind = "botbin.image"
	}
	finish, err := meter.Begin(ctx, kind)
	if err != nil {
		return "", err
	}
	receipt := v1.MeterEvent{Status: "unknown"}
	defer func() { finish(receipt) }()
	r, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("paste unavailable")
	}
	defer r.Body.Close()
	if r.StatusCode/100 == 2 {
		receipt.Status = "measured"
		receipt.Units = size
	} else if r.StatusCode/100 == 4 {
		receipt.Status = "rejected"
	}
	var out struct {
		URL string `json:"viewer_url"`
		Raw string `json:"raw_url"`
	}
	if r.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(r.Body, 32768)).Decode(&out) != nil || !v1.ViewerURL(out.URL) {
		return "", errors.New("paste rejected")
	}
	if raw {
		if !v1.ImageURL(out.Raw) {
			return "", errors.New("invalid image receipt")
		}
		return out.Raw, nil
	}
	return out.URL, nil
}
