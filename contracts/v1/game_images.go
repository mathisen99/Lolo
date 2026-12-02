package v1

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

func ValidGameImages(images [][]byte) bool {
	if len(images) > MaxGameImages {
		return false
	}
	total := 0
	for _, b := range images {
		total += len(b)
		if total > MaxGameImageBytes {
			return false
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
			return false
		}
	}
	return true
}
