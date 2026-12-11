package weather

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

type weatherCardFaces struct {
	Title font.Face
	Hero  font.Face
	H2    font.Face
	Body  font.Face
	Small font.Face
	Icon  font.Face
}

func weatherCardFontPaths() []string {
	return []string{
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc",
		"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJKsc-Regular.otf",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
		"/usr/share/fonts/truetype/arphic/ukai.ttc",
		"/usr/share/fonts/truetype/arphic/uming.ttc",
		// darwin dev machines; tried only after the deployed Linux paths.
		"/System/Library/Fonts/PingFang.ttc",
		"/System/Library/Fonts/STHeiti Medium.ttc",
		"/System/Library/Fonts/STHeiti Light.ttc",
		"/System/Library/Fonts/Hiragino Sans GB.ttc",
		"/System/Library/Fonts/Supplemental/Songti.ttc",
		"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
	}
}

func loadWeatherCardFaces(paths []string) (weatherCardFaces, error) {
	parsed, err := firstWeatherCardFont(paths)
	if err != nil {
		return weatherCardFaces{}, err
	}
	faces := weatherCardFaces{}
	for _, entry := range []struct {
		destination *font.Face
		size        float64
	}{
		{destination: &faces.Title, size: 76},
		{destination: &faces.Hero, size: 228},
		{destination: &faces.H2, size: 38},
		{destination: &faces.Body, size: 30},
		{destination: &faces.Small, size: 24},
		{destination: &faces.Icon, size: 60},
	} {
		face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: entry.size, DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			return weatherCardFaces{}, fmt.Errorf("create %.0fpx font face: %w", entry.size, err)
		}
		*entry.destination = face
	}
	return faces, nil
}

func firstWeatherCardFont(paths []string) (*opentype.Font, error) {
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 {
			continue
		}
		if parsed, err := parseWeatherCardFont(raw); err == nil && weatherFontSupportsChinese(parsed) {
			return parsed, nil
		}
	}
	return nil, errors.New("no readable Chinese weather card font")
}

func parseWeatherCardFont(raw []byte) (*opentype.Font, error) {
	if parsed, err := opentype.Parse(raw); err == nil && weatherFontSupportsChinese(parsed) {
		return parsed, nil
	}
	collection, err := opentype.ParseCollection(raw)
	if err != nil {
		return nil, err
	}
	var fallback *opentype.Font
	for i := 0; i < collection.NumFonts(); i++ {
		font, err := collection.Font(i)
		if err != nil || !weatherFontSupportsChinese(font) {
			continue
		}
		if weatherFontIsSimplifiedChinese(font) {
			return font, nil
		}
		if fallback == nil {
			fallback = font
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, errors.New("no usable font in collection")
}

func weatherFontIsSimplifiedChinese(font *opentype.Font) bool {
	var buf sfnt.Buffer
	for _, id := range []sfnt.NameID{sfnt.NameIDFamily, sfnt.NameIDFull, sfnt.NameIDPostScript} {
		name, err := font.Name(&buf, id)
		if err != nil {
			continue
		}
		name = strings.ToLower(name)
		if strings.Contains(name, "cjk sc") || strings.Contains(name, "pingfang sc") ||
			strings.Contains(name, "simplified chinese") || strings.Contains(name, "gb") {
			return true
		}
	}
	return false
}

func weatherFontSupportsChinese(font *opentype.Font) bool {
	if font == nil {
		return false
	}
	var buf sfnt.Buffer
	for _, r := range []rune("天气温馨提示杭州多云雨") {
		index, err := font.GlyphIndex(&buf, r)
		if err != nil || index == 0 {
			return false
		}
	}
	return true
}
