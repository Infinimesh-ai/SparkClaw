package weather

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func drawCenteredTemperature(img *image.RGBA, faces weatherCardFaces, cx, baseline int, value string, c color.Color) {
	number, unit := splitTemperatureDisplay(value)
	total := textAdvance(faces.Hero, number) + textAdvance(faces.H2, unit) + 18
	x := cx - total/2
	drawText(img, faces.Hero, x, baseline, number, c)
	drawText(img, faces.H2, x+textAdvance(faces.Hero, number)+18, baseline-126, unit, c)
}

func drawAlertPill(img *image.RGBA, faces weatherCardFaces, cx, cy int, text string) {
	if strings.TrimSpace(text) == "" {
		text = "天气提醒"
	}
	w := 360
	x := cx - w/2
	fillRoundedRect(img, x, cy-48, w, 78, 39, color.RGBA{58, 126, 216, 190})
	drawCircle(img, x+58, cy-9, 32, color.RGBA{255, 190, 24, 255})
	drawText(img, faces.H2, x+45, cy+6, "!", color.RGBA{255, 255, 255, 255})
	drawText(img, faces.H2, x+102, cy+5, text, color.RGBA{255, 255, 255, 255})
}

func drawGlassCard(img *image.RGBA, x, y, w, h, r int, c color.RGBA) {
	fillRoundedRect(img, x, y, w, h, r, c)
	fillRoundedRect(img, x+2, y+2, w-4, h/2, r-2, color.RGBA{255, 255, 255, 24})
}

func drawHourlyForecastCard(img *image.RGBA, faces weatherCardFaces, x, y, w, h int, data weatherCardData, kind string) {
	drawGlassCard(img, x, y, w, h, 42, color.RGBA{65, 128, 212, 184})
	slots := weatherForecastSlots(data, kind)
	colW := w / len(slots)
	for i, slot := range slots {
		cx := x + colW*i + colW/2
		drawCenteredText(img, faces.Body, cx, y+58, slot.Label, color.RGBA{255, 255, 255, 255})
		drawSmallWeatherIcon(img, cx, y+102, slot.Kind)
		drawCenteredText(img, faces.H2, cx, y+178, displayTemperature(slot.Temp), color.RGBA{255, 255, 255, 255})
	}
}

func drawSmallWeatherIcon(img *image.RGBA, cx, cy int, kind string) {
	switch kind {
	case "unknown":
		drawCircle(img, cx, cy, 24, color.RGBA{222, 232, 244, 240})
		drawCenteredText(img, basicfont.Face7x13, cx, cy+5, "?", color.RGBA{73, 100, 132, 255})
	case "rain":
		drawCircle(img, cx-10, cy, 16, color.RGBA{255, 255, 255, 245})
		drawCircle(img, cx+8, cy-10, 21, color.RGBA{255, 255, 255, 245})
		drawCircle(img, cx+26, cy+2, 15, color.RGBA{255, 255, 255, 245})
		drawThickLine(img, cx-9, cy+25, cx-17, cy+43, 4, color.RGBA{230, 242, 255, 220})
		drawThickLine(img, cx+14, cy+25, cx+6, cy+43, 4, color.RGBA{230, 242, 255, 220})
	case "clear":
		drawCircle(img, cx, cy, 21, color.RGBA{255, 201, 32, 255})
		for i := 0; i < 8; i++ {
			a := float64(i) * math.Pi / 4
			drawThickLine(img, cx+int(math.Cos(a)*29), cy+int(math.Sin(a)*29), cx+int(math.Cos(a)*40), cy+int(math.Sin(a)*40), 4, color.RGBA{255, 201, 32, 230})
		}
	default:
		drawCircle(img, cx+18, cy-14, 18, color.RGBA{255, 198, 24, 255})
		drawCircle(img, cx-14, cy+3, 17, color.RGBA{255, 255, 255, 245})
		drawCircle(img, cx+6, cy-5, 23, color.RGBA{255, 255, 255, 245})
		drawCircle(img, cx+27, cy+4, 17, color.RGBA{255, 255, 255, 245})
		fillRoundedRect(img, cx-28, cy+7, 64, 21, 11, color.RGBA{255, 255, 255, 245})
	}
}

func drawCenteredText(img *image.RGBA, face font.Face, cx, y int, text string, c color.Color) {
	drawText(img, face, cx-textAdvance(face, text)/2, y, text, c)
}

func drawInfoCard(img *image.RGBA, faces weatherCardFaces, x, y, w, h int, bg color.RGBA, title, body string, accent, text color.Color) {
	fillRoundedRect(img, x, y, w, h, 48, bg)
	drawText(img, faces.H2, x+76, y+128, title, accent)
	lines := splitCardLines(body, 18)
	for i, line := range lines {
		if i >= 3 {
			break
		}
		drawText(img, faces.Body, x+80, y+214+i*66, line, text)
	}
}

func drawWeatherHeroIcon(img *image.RGBA, x, y, size int, kind string) {
	switch kind {
	case "rain":
		drawCloudIcon(img, x+70, y+106, size, true, false)
	case "snow":
		drawCloudIcon(img, x+70, y+106, size, false, true)
	case "clear":
		drawSunIcon(img, x+20, y+18, 188)
	default:
		drawSunIcon(img, x+12, y+10, 170)
		drawCloudIcon(img, x+98, y+118, size, false, false)
	}
}

func drawSunIcon(img *image.RGBA, cx, cy, radius int) {
	yellow := color.RGBA{255, 193, 24, 255}
	drawCircle(img, cx+radius, cy+radius, radius, yellow)
	for i := 0; i < 10; i++ {
		angle := float64(i) * math.Pi / 5
		x1 := cx + radius + int(math.Cos(angle)*float64(radius+32))
		y1 := cy + radius + int(math.Sin(angle)*float64(radius+32))
		x2 := cx + radius + int(math.Cos(angle)*float64(radius+76))
		y2 := cy + radius + int(math.Sin(angle)*float64(radius+76))
		drawThickLine(img, x1, y1, x2, y2, 18, yellow)
	}
}

func drawCloudIcon(img *image.RGBA, x, y, size int, rain, snow bool) {
	cloud := color.RGBA{224, 239, 252, 255}
	shadow := color.RGBA{205, 226, 246, 255}
	drawCircle(img, x+116, y+138, 92, cloud)
	drawCircle(img, x+234, y+98, 124, cloud)
	drawCircle(img, x+358, y+148, 106, cloud)
	fillRoundedRect(img, x+80, y+150, size-20, 116, 56, cloud)
	fillRoundedRect(img, x+122, y+242, size-100, 24, 12, shadow)
	drop := color.RGBA{0, 122, 45, 255}
	for i := 0; i < 4; i++ {
		dx := x + 132 + i*82
		if rain {
			drawThickLine(img, dx, y+306, dx-18, y+360, 10, drop)
		}
		if snow {
			drawText(img, basicfont.Face7x13, dx, y+340, "*", drop)
		}
	}
}

func drawHatIcon(img *image.RGBA, cx, cy int, c color.Color) {
	drawThickLine(img, cx-80, cy+40, cx+86, cy+40, 10, c)
	drawThickLine(img, cx-104, cy+24, cx-80, cy+40, 10, c)
	drawThickLine(img, cx+86, cy+40, cx+112, cy+20, 10, c)
	drawArc(img, cx, cy+4, 72, math.Pi, 2*math.Pi, 10, c)
	drawThickLine(img, cx-72, cy+4, cx+72, cy+4, 10, c)
	drawThickLine(img, cx-58, cy-22, cx+56, cy+6, 9, c)
}

func drawUmbrellaIcon(img *image.RGBA, cx, cy int, c color.Color) {
	drawArc(img, cx, cy+8, 82, math.Pi, 2*math.Pi, 10, c)
	drawThickLine(img, cx-82, cy+8, cx+82, cy+8, 8, c)
	drawThickLine(img, cx, cy+8, cx, cy+110, 10, c)
	drawArc(img, cx+24, cy+108, 28, 0, math.Pi, 8, c)
	for i := -2; i <= 2; i++ {
		drawCircle(img, cx+i*42, cy-64-int(math.Abs(float64(i))*10), 9, c)
		drawThickLine(img, cx+i*42, cy-52-int(math.Abs(float64(i))*10), cx+i*42-10, cy-26, 7, c)
	}
}

func fillRoundedRect(img *image.RGBA, x, y, w, h, r int, c color.RGBA) {
	for py := y; py < y+h; py++ {
		for px := x; px < x+w; px++ {
			dx := 0
			if px < x+r {
				dx = x + r - px
			} else if px >= x+w-r {
				dx = px - (x + w - r - 1)
			}
			dy := 0
			if py < y+r {
				dy = y + r - py
			} else if py >= y+h-r {
				dy = py - (y + h - r - 1)
			}
			if dx > 0 && dy > 0 && dx*dx+dy*dy > r*r {
				continue
			}
			blendRGBA(img, px, py, c)
		}
	}
}

func drawCircle(img *image.RGBA, cx, cy, r int, c color.Color) {
	rgba := color.RGBAModel.Convert(c).(color.RGBA)
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= r*r {
				blendRGBA(img, x, y, rgba)
			}
		}
	}
}

func drawArc(img *image.RGBA, cx, cy, r int, start, end float64, width int, c color.Color) {
	rgba := color.RGBAModel.Convert(c).(color.RGBA)
	for a := start; a <= end; a += 0.01 {
		x := cx + int(math.Cos(a)*float64(r))
		y := cy + int(math.Sin(a)*float64(r))
		drawCircle(img, x, y, width/2, rgba)
	}
}

func drawThickLine(img *image.RGBA, x1, y1, x2, y2, width int, c color.Color) {
	rgba := color.RGBAModel.Convert(c).(color.RGBA)
	steps := int(math.Hypot(float64(x2-x1), float64(y2-y1)))
	if steps <= 0 {
		drawCircle(img, x1, y1, width/2, rgba)
		return
	}
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := int(float64(x1)*(1-t) + float64(x2)*t)
		y := int(float64(y1)*(1-t) + float64(y2)*t)
		drawCircle(img, x, y, width/2, rgba)
	}
}

func drawClockIcon(img *image.RGBA, cx, cy int, c color.Color) {
	drawArc(img, cx, cy, 24, 0, 2*math.Pi, 8, c)
	drawThickLine(img, cx, cy, cx, cy-14, 6, c)
	drawThickLine(img, cx, cy, cx+12, cy+8, 6, c)
}

func blendRGBA(img *image.RGBA, x, y int, src color.RGBA) {
	if !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	if src.A == 255 {
		img.SetRGBA(x, y, src)
		return
	}
	dst := img.RGBAAt(x, y)
	a := float64(src.A) / 255
	img.SetRGBA(x, y, color.RGBA{
		R: uint8(float64(src.R)*a + float64(dst.R)*(1-a)),
		G: uint8(float64(src.G)*a + float64(dst.G)*(1-a)),
		B: uint8(float64(src.B)*a + float64(dst.B)*(1-a)),
		A: 255,
	})
}

func drawVerticalGradient(img *image.RGBA, top, bottom color.RGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		t := float64(y-b.Min.Y) / float64(b.Dy())
		c := color.RGBA{
			R: uint8(float64(top.R)*(1-t) + float64(bottom.R)*t),
			G: uint8(float64(top.G)*(1-t) + float64(bottom.G)*t),
			B: uint8(float64(top.B)*(1-t) + float64(bottom.B)*t),
			A: 255,
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func drawRoundedLikeRect(img *image.RGBA, x, y, w, h int, c color.Color) {
	draw.Draw(img, image.Rect(x, y, x+w, y+h), &image.Uniform{c}, image.Point{}, draw.Over)
}

func drawPill(img *image.RGBA, face font.Face, x, y int, text string, c color.Color) {
	draw.Draw(img, image.Rect(x, y-36, x+320, y+20), &image.Uniform{color.RGBA{236, 253, 245, 255}}, image.Point{}, draw.Over)
	drawText(img, face, x+20, y, text, c)
}

func drawText(img *image.RGBA, face font.Face, x, y int, text string, c color.Color) {
	if strings.TrimSpace(text) == "" {
		return
	}
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

func drawTemperature(img *image.RGBA, faces weatherCardFaces, x, y int, value string, c color.Color) {
	number, unit := splitTemperatureDisplay(value)
	drawText(img, faces.Hero, x, y, number, c)
	advance := textAdvance(faces.Hero, number)
	drawText(img, faces.H2, x+advance+6, y-86, unit, c)
}

func textAdvance(face font.Face, text string) int {
	if face == nil || text == "" {
		return 0
	}
	d := &font.Drawer{Face: face}
	return (d.MeasureString(text) + fixed.I(1)/2).Round()
}
