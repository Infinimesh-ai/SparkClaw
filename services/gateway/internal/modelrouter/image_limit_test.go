package modelrouter

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func testJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y += 7 {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestLimitImagePixelsScalesLargeImagesProportionally(t *testing.T) {
	input := ImageInput{ContentType: "image/jpeg", Content: testJPEG(t, 1600, 1200)}
	limited := limitImagePixels(input, 480000)
	config, format, err := image.DecodeConfig(bytes.NewReader(limited.Content))
	if err != nil || format != "jpeg" || limited.ContentType != "image/jpeg" {
		t.Fatalf("limited image is not a JPEG: %v %s %s", err, format, limited.ContentType)
	}
	if config.Width*config.Height > 480000 || config.Width != 800 || config.Height != 600 {
		t.Fatalf("limited size = %dx%d, want 800x600", config.Width, config.Height)
	}
	if estimateImageTokens(limited, 32) >= estimateImageTokens(input, 32) {
		t.Fatal("the admission estimate did not follow the limited image")
	}
}

func TestLimitImagePixelsKeepsSmallUndecodableAndUnlimitedImages(t *testing.T) {
	small := ImageInput{ContentType: "image/jpeg", Content: testJPEG(t, 400, 300)}
	if got := limitImagePixels(small, 480000); !bytes.Equal(got.Content, small.Content) {
		t.Fatal("an image within the limit was re-encoded")
	}
	large := ImageInput{ContentType: "image/jpeg", Content: testJPEG(t, 1600, 1200)}
	if got := limitImagePixels(large, 0); !bytes.Equal(got.Content, large.Content) {
		t.Fatal("a profile without a limit changed the image")
	}
	raw := ImageInput{ContentType: "image/heic", Content: []byte("not an image we can decode")}
	if got := limitImagePixels(raw, 480000); !bytes.Equal(got.Content, raw.Content) || got.ContentType != raw.ContentType {
		t.Fatal("an undecodable image was changed")
	}
}
