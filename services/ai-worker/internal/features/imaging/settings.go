package imaging

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/openai/openai-go/v3"
	"lolo.local/contracts/toolspec"
)

const DefaultModel = sdk.ImageModelGPTImage2_6Flare

type Settings struct {
	Model, Format, Size, Quality, Background string
	SVGAuthor                                string
	Frames, FrameMS                          int64
}

func Resolve(args map[string]*string, defaultModel string, edit bool) (Settings, error) {
	for field, allowed := range toolspec.ImageChoices {
		if !slices.Contains(allowed, *args[field]) {
			return Settings{}, fmt.Errorf("invalid_image_%s", field)
		}
	}
	s := Settings{Model: defaultModel, Format: *args["format"], Size: *args["size"], Quality: *args["quality"], Background: *args["background"]}
	if s.Model == "" {
		s.Model = DefaultModel
	}
	switch *args["model"] {
	case "flare":
		s.Model = DefaultModel
	case "sunburst":
		s.Model = sdk.ImageModelGPTImage2_6Sunburst
	}
	if s.Format == "svg" && edit {
		return s, errors.New("svg_output_requires_new_image")
	}
	if s.Background == "transparent" && (s.Format == "jpeg" || s.Format == "gif") {
		return s, errors.New("transparency_requires_png_webp_or_svg")
	}
	if s.Size == "default" {
		s.Size = "auto"
		if !edit && s.Format != "gif" {
			s.Size = "1024x1024"
		}
	}
	if s.Size != "auto" && !validSize(s.Size, s.Format == "gif") {
		return s, errors.New("unsupported_image_dimensions")
	}
	var err error
	s.Frames, err = animationValue(*args["frames"], s.Format, 2, 16)
	if err == nil {
		s.FrameMS, err = animationValue(*args["frame_ms"], s.Format, 20, 2000)
	}
	return s, err
}
func validSize(size string, animated bool) bool {
	x, y, ok := strings.Cut(size, "x")
	w, e1 := strconv.Atoi(x)
	h, e2 := strconv.Atoi(y)
	if !ok || e1 != nil || e2 != nil || w < 16 || h < 16 || w > 3840 || h > 3840 || w%16 != 0 || h%16 != 0 || size != fmt.Sprintf("%dx%d", w, h) {
		return false
	}
	if animated {
		return true
	} // The provider applies its per-model GIF frame/pixel budget.
	return w <= 3*h && h <= 3*w && w*h >= 655360 && w*h <= 8294400
}
func animationValue(raw, format string, min, max int64) (int64, error) {
	if raw == "default" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if format != "gif" || err != nil || v < min || v > max {
		return 0, errors.New("invalid_gif_timing_or_frame_count")
	}
	return v, nil
}
func (s Settings) Detail(op string) string {
	return fmt.Sprintf("%s %s %s %s, quality %s, background %s", op, s.Model, s.Format, s.Size, s.Quality, s.Background)
}
