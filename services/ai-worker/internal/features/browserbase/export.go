package browserbase

import (
	"context"
	"encoding/base64"
	"errors"
)

const maxCaptureBytes = 8 << 20

var errCaptureSize = errors.New("capture_too_large")
var errCapture = errors.New("capture_failed")

func (d *cdp) export(ctx context.Context, mode, target string) ([]byte, error) {
	if mode == "pdf" {
		return d.printPDF(ctx)
	}
	params := map[string]any{"format": "png", "captureBeyondViewport": false}
	if target == "full" {
		var metrics struct {
			CSSContentSize struct{ Width, Height float64 }
		}
		if d.call(ctx, "Page.getLayoutMetrics", map[string]any{}, &metrics) != nil {
			return nil, errCapture
		}
		size := metrics.CSSContentSize
		if size.Width <= 0 || size.Height <= 0 || size.Width*size.Height > 16_000_000 || size.Width > 16384 || size.Height > 16384 {
			return nil, errCaptureSize
		}
		params["clip"] = map[string]any{"x": 0, "y": 0, "width": size.Width, "height": size.Height, "scale": 1}
		params["captureBeyondViewport"] = true
	}
	var shot struct{ Data []byte }
	if d.call(ctx, "Page.captureScreenshot", params, &shot) != nil || len(shot.Data) == 0 {
		return nil, errCapture
	}
	if len(shot.Data) > maxCaptureBytes {
		return nil, errCaptureSize
	}
	return shot.Data, nil
}

func (d *cdp) printPDF(ctx context.Context) ([]byte, error) {
	var pdf struct{ Stream string }
	params := map[string]any{"printBackground": true, "preferCSSPageSize": true, "transferMode": "ReturnAsStream"}
	if d.call(ctx, "Page.printToPDF", params, &pdf) != nil || pdf.Stream == "" {
		return nil, errCapture
	}
	defer d.call(ctx, "IO.close", map[string]string{"handle": pdf.Stream}, nil)
	var data []byte
	for {
		var chunk struct {
			Data               string
			EOF, Base64Encoded bool
		}
		if d.call(ctx, "IO.read", map[string]any{"handle": pdf.Stream, "size": 128 << 10}, &chunk) != nil {
			return nil, errCapture
		}
		part := []byte(chunk.Data)
		if chunk.Base64Encoded {
			var err error
			part, err = base64.StdEncoding.DecodeString(chunk.Data)
			if err != nil {
				return nil, errCapture
			}
		}
		if len(data)+len(part) > maxCaptureBytes {
			return nil, errCaptureSize
		}
		data = append(data, part...)
		if chunk.EOF {
			return data, nil
		}
		if len(chunk.Data) == 0 {
			return nil, errCapture
		}
	}
}
