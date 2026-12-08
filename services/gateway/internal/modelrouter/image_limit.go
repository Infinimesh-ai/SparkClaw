package modelrouter

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math"

	"golang.org/x/image/draw"
)

// limitImagePixels scales an image down proportionally when its width ×
// height exceeds maxPixels, the per-image limit of the physical model's
// capacity profile. Vision cost grows with pixels while the serving side sets
// no limit of its own, so one phone photo could otherwise take a large share
// of the window. Images within the limit, images that cannot be decoded, and
// profiles without a limit are sent unchanged.
func limitImagePixels(input ImageInput, maxPixels int) ImageInput {
	if maxPixels <= 0 || len(input.Content) == 0 {
		return input
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(input.Content))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width*config.Height <= maxPixels {
		return input
	}
	source, _, err := image.Decode(bytes.NewReader(input.Content))
	if err != nil {
		return input
	}
	scale := math.Sqrt(float64(maxPixels) / float64(config.Width*config.Height))
	width := max(1, int(math.Floor(float64(config.Width)*scale)))
	height := max(1, int(math.Floor(float64(config.Height)*scale)))
	target := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(target, target.Bounds(), source, source.Bounds(), draw.Src, nil)
	var encoded bytes.Buffer
	contentType := "image/jpeg"
	if format == "png" {
		contentType = "image/png"
		err = png.Encode(&encoded, target)
	} else {
		err = jpeg.Encode(&encoded, target, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		return input
	}
	return ImageInput{ContentType: contentType, Content: encoded.Bytes()}
}
