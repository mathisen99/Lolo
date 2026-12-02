package imaging

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"lolo.local/ai-worker/internal/meter"

	sdk "github.com/openai/openai-go/v3"
	"lolo.local/ai-worker/internal/features/attachment"
	v1 "lolo.local/contracts/v1"
)

type File struct {
	Data       []byte
	Name, MIME string
}
type Uploader interface {
	UploadImage(context.Context, File) (string, error)
}

func Make(ctx context.Context, client sdk.Client, s Settings, prompt string, source *attachment.Document, upload Uploader) (string, v1.Usage, error) {
	var resp *sdk.ImagesResponse
	var err error
	if source == nil {
		p := sdk.ImageGenerateParams{Model: s.Model, Prompt: prompt, N: sdk.Int(1),
			Quality: sdk.ImageGenerateParamsQuality(s.Quality), OutputFormat: sdk.ImageGenerateParamsOutputFormat(s.Format),
			Size: sdk.ImageGenerateParamsSize(s.Size), Background: sdk.ImageGenerateParamsBackground(s.Background)}
		if s.Frames > 0 {
			p.FrameCount = sdk.Int(s.Frames)
		}
		if s.FrameMS > 0 {
			p.FrameDurationMs = sdk.Int(s.FrameMS)
		}
		resp, err = meter.Image(ctx, s.Model, s.Format, "openai.image_generate", func() (*sdk.ImagesResponse, error) { return client.Images.Generate(ctx, p) })
		// Some projects require an explicit vector author and others reject the
		// field. Only retry the pre-generation, missing-parameter response.
		var api *sdk.Error
		if s.Format == "svg" && s.SVGAuthor != "" && errors.As(err, &api) && api.StatusCode == 400 && api.Code == "missing_required_parameter" && api.Param == "svg.model" {
			p.Svg = sdk.ImageGenerateParamsSvg{Model: s.SVGAuthor}
			resp, err = meter.Image(ctx, s.Model, s.Format, "openai.image_generate", func() (*sdk.ImagesResponse, error) { return client.Images.Generate(ctx, p) })
		}
	} else {
		p := sdk.ImageEditParams{Model: s.Model, Prompt: prompt, N: sdk.Int(1),
			Quality: sdk.ImageEditParamsQuality(s.Quality), OutputFormat: sdk.ImageEditParamsOutputFormat(s.Format),
			Size: sdk.ImageEditParamsSize(s.Size), Background: sdk.ImageEditParamsBackground(s.Background),
			Image: sdk.ImageEditParamsImageUnion{OfFile: sdk.File(bytes.NewReader(source.Data), source.Name, source.MIME)}}
		if s.Frames > 0 {
			p.FrameCount = sdk.Int(s.Frames)
		}
		if s.FrameMS > 0 {
			p.FrameDurationMs = sdk.Int(s.FrameMS)
		}
		resp, err = meter.Image(ctx, s.Model, s.Format, "openai.image_edit", func() (*sdk.ImagesResponse, error) { return client.Images.Edit(ctx, p) })
	}
	u := v1.Usage{Rounds: 1}
	if err != nil {
		return "", u, providerError(err)
	}
	u.Input = resp.Usage.InputTokens + resp.SvgUsage.InputTokens
	u.Output = resp.Usage.OutputTokens + resp.SvgUsage.OutputTokens
	u.Reasoning = resp.SvgUsage.ReasoningTokens
	if len(resp.Data) != 1 || len(resp.Data[0].B64JSON) > 28<<20 {
		return "", u, errors.New("invalid_image_response")
	}
	data, e := base64.StdEncoding.DecodeString(resp.Data[0].B64JSON)
	if e != nil {
		return "", u, errors.New("invalid_image_response")
	}
	file, e := outputFile(s.Format, data)
	if e != nil {
		return "", u, e
	}
	link, e := upload.UploadImage(ctx, file)
	if e != nil || !v1.ImageURL(link) {
		return "", u, errors.New("image_upload_failed")
	}
	return link, u, nil
}
func providerError(err error) error {
	var api *sdk.Error
	if errors.As(err, &api) {
		switch api.StatusCode {
		case 400, 422:
			return errors.New("image_request_rejected")
		case 403, 404:
			return errors.New("image_model_or_format_unavailable")
		case 429:
			return errors.New("image_provider_rate_limit")
		}
	}
	return errors.New("image_provider_unavailable")
}
