package documents

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxImageInspectLongEdge = 2400
const maxImageModelBytes = 4 << 20

type PreparedImage struct {
	Content        []byte
	ContentType    string
	Width          int
	Height         int
	OriginalWidth  int
	OriginalHeight int
	OriginalBytes  int
	Resized        bool
	ResizeNote     string
	FallbackPolicy string
}

func SupportedImageContentType(contentType string) bool {
	return document.IsSupportedImageContentType(contentType)
}

func imageDimensions(raw []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func PrepareImageForModel(raw []byte, contentType string) (PreparedImage, error) {
	width, height := imageDimensions(raw)
	out := PreparedImage{
		Content:        raw,
		ContentType:    strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0])),
		Width:          width,
		Height:         height,
		OriginalWidth:  width,
		OriginalHeight: height,
		OriginalBytes:  len(raw),
	}
	if width <= 0 || height <= 0 {
		out.ResizeNote = "Image dimensions could not be decoded; sent original bytes to the model."
		out.FallbackPolicy = "image.inspect_dimension_decode_failed_original_sent"
		return out, nil
	}
	longEdge := width
	if height > longEdge {
		longEdge = height
	}
	if longEdge <= maxImageInspectLongEdge && len(raw) <= maxImageModelBytes {
		out.ResizeNote = "Image was within the tested multimodal size budget; sent original bytes to the model."
		return out, nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		out.ResizeNote = "Image exceeded the tested size budget, but could not be decoded for resizing; sent original bytes to the model."
		out.FallbackPolicy = "image.inspect_resize_decode_failed_original_sent"
		return out, nil
	}
	newWidth, newHeight := scaledDimensions(width, height, min(longEdge, maxImageInspectLongEdge))
	var encoded []byte
	for attempt := 0; attempt < 6; attempt++ {
		resized := resizeHighQuality(decoded, newWidth, newHeight)
		quality := max(62, 86-attempt*6)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: quality}); err != nil {
			return PreparedImage{}, err
		}
		encoded = buf.Bytes()
		if len(encoded) <= maxImageModelBytes {
			break
		}
		newWidth = max(1, newWidth*4/5)
		newHeight = max(1, newHeight*4/5)
	}
	if len(encoded) > maxImageModelBytes {
		return PreparedImage{}, errors.New("image could not be prepared within the Fast model input budget")
	}
	out.Content = encoded
	out.ContentType = "image/jpeg"
	out.Width = newWidth
	out.Height = newHeight
	out.Resized = true
	out.ResizeNote = "Image exceeded the tested Fast-model dimensions or byte budget; a high-quality resized copy was sent while the original was preserved."
	return out, nil
}

func scaledDimensions(width, height, maxLongEdge int) (int, int) {
	if width <= 0 || height <= 0 || maxLongEdge <= 0 {
		return width, height
	}
	if width >= height {
		newWidth := maxLongEdge
		newHeight := max(1, int(float64(height)*float64(maxLongEdge)/float64(width)))
		return newWidth, newHeight
	}
	newHeight := maxLongEdge
	newWidth := max(1, int(float64(width)*float64(maxLongEdge)/float64(height)))
	return newWidth, newHeight
}

func resizeHighQuality(src image.Image, width, height int) *image.RGBA {
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, src.Bounds(), draw.Over, nil)
	opaque := image.NewRGBA(scaled.Bounds())
	stddraw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	stddraw.Draw(opaque, opaque.Bounds(), scaled, image.Point{}, stddraw.Over)
	return opaque
}
