package weather

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// CardWidth and CardHeight are the rendered weather card size in pixels.
const (
	CardWidth  = 900
	CardHeight = 1200
)

type weatherCardData struct {
	Location        string
	UpdatedAt       string
	Condition       string
	Temperature     string
	MissingData     bool
	FeelsLike       string
	Humidity        string
	Wind            string
	Precip          string
	UV              string
	Suggestion      string
	Forecast        []weatherForecastDay
	Hourly          []weatherForecastHour
	Source          string
	displayLocation *time.Location
}

type weatherForecastDay struct {
	Date      string
	MinTemp   string
	MaxTemp   string
	Condition string
	Rain      string
}

type weatherForecastHour struct {
	Time      string
	Temp      string
	Condition string
	Rain      string
}

func renderWeatherCard(host core.Host, ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	payloadRef := strings.TrimSpace(core.StringArg(args, "weather_payload_ref", ""))
	repository := host.Repository()
	if payloadRef == "" || repository == nil {
		return core.Result{}, errors.New("weather card requires a governed weather payload reference")
	}
	call, ok, err := repository.GetToolCall(ctx, payloadRef)
	if err != nil {
		return core.Result{}, errors.New("weather payload is temporarily unavailable")
	}
	if !ok || call.SessionID != sessionID || call.RunID != runID {
		return core.Result{}, errors.New("weather payload reference is outside the current run")
	}
	payload, err := weatherPayloadFromCall(call)
	if err != nil {
		return core.Result{}, err
	}
	data := weatherCardDataFromPayload(payload)
	data.displayLocation, err = weatherCardDisplayLocation(host, ctx, runID, payload.Timezone)
	if err != nil {
		return core.Result{}, errors.New("weather workflow context is temporarily unavailable")
	}
	if strings.TrimSpace(data.UpdatedAt) == "" {
		data.UpdatedAt = weatherCardNow(data.displayLocation).Format("2006-01-02 15:04")
	}
	if strings.TrimSpace(data.Suggestion) == "" {
		data.Suggestion = weatherSuggestion(data)
	}
	img, err := drawWeatherCard(data)
	if err != nil {
		return core.Result{}, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return core.Result{}, err
	}
	relPath, absPath, err := writeMediaPNG(host, ctx, buf.Bytes(), sessionID, "weather_card")
	if err != nil {
		return core.Result{}, err
	}
	now := time.Now().UTC()
	sum := sha256.Sum256(buf.Bytes())
	object := app.ArtifactObject{
		ID:          app.NewID("obj"),
		Kind:        "media_weather_card",
		RunID:       runID,
		SessionID:   sessionID,
		Backend:     "workspace",
		Key:         relPath,
		URI:         "workspace://" + filepath.ToSlash(relPath),
		Path:        absPath,
		ContentType: "image/png",
		Bytes:       len(buf.Bytes()),
		CreatedAt:   now,
	}
	if repository != nil {
		stored, err := repository.SaveArtifactObject(ctx, object)
		if err != nil {
			return core.Result{}, fmt.Errorf("save weather artifact metadata: %w", err)
		}
		object = stored
	}
	return core.Result{Output: map[string]any{
		"status":       "completed",
		"media_path":   filepath.ToSlash(relPath),
		"path":         absPath,
		"uri":          object.URI,
		"artifact_id":  object.ID,
		"content_type": "image/png",
		"bytes":        len(buf.Bytes()),
		"width":        CardWidth,
		"height":       CardHeight,
		"sha256":       hex.EncodeToString(sum[:]),
		"summary":      fmt.Sprintf("%s天气卡片", data.Location),
		"untrusted":    true,
	}}, nil
}

func weatherCardDisplayLocation(host core.Host, ctx context.Context, runID, payloadTimezone string) (*time.Location, error) {
	if repository := host.Repository(); repository != nil {
		if run, ok, err := repository.GetRun(ctx, runID); err != nil {
			return nil, err
		} else if ok && run.MessageContext != nil {
			if location, ok := loadWeatherCardLocation(run.MessageContext.ClientTimezone); ok {
				return location, nil
			}
		}
	}
	if location, ok := loadWeatherCardLocation(payloadTimezone); ok {
		return location, nil
	}
	return time.Local, nil
}

func loadWeatherCardLocation(value string) (*time.Location, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, false
	}
	location, err := time.LoadLocation(value)
	return location, err == nil
}

func writeMediaPNG(host core.Host, ctx context.Context, raw []byte, sessionID, prefix string) (string, string, error) {
	root := strings.TrimSpace(host.Config().Workspaces.DefaultRoot)
	repository := host.Repository()
	if strings.TrimSpace(sessionID) != "" && repository != nil {
		session, ok, err := repository.GetSession(ctx, sessionID)
		if err != nil {
			return "", "", fmt.Errorf("resolve media session workspace: %w", err)
		}
		if ok && strings.TrimSpace(session.WorkspaceRoot) != "" {
			root = strings.TrimSpace(session.WorkspaceRoot)
		}
	}
	if root == "" {
		return "", "", errors.New("workspace root is not configured")
	}
	relPath := filepath.Join("media", time.Now().UTC().Format("20060102"), app.NewID(prefix)+".png")
	absPath := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(absPath, raw, 0o644); err != nil {
		return "", "", err
	}
	return filepath.ToSlash(relPath), absPath, nil
}

func drawWeatherCard(data weatherCardData) (image.Image, error) {
	img := image.NewRGBA(image.Rect(0, 0, CardWidth, CardHeight))
	drawVerticalGradient(img, color.RGBA{70, 126, 208, 255}, color.RGBA{165, 202, 235, 255})
	faces, err := loadWeatherCardFaces(weatherCardFontPaths())
	if err != nil {
		return nil, fmt.Errorf("weather card font unavailable: %w", err)
	}

	temp := displayTemperature(data.Temperature)
	condition := displayCondition(data.Condition)
	weatherKind := classifyWeatherKind(data)
	alertTitle, _ := weatherAlert(data, weatherKind)
	tipTitle, tipBody := weatherWarmTip(data, weatherKind)

	white := color.RGBA{255, 255, 255, 255}
	softWhite := color.RGBA{232, 242, 255, 255}
	card := color.RGBA{70, 135, 220, 184}

	drawCenteredText(img, faces.Body, CardWidth/2, 86, fallbackText(data.Location, "天气"), white)
	drawCenteredTemperature(img, faces, CardWidth/2, 318, temp, white)
	drawCenteredText(img, faces.H2, CardWidth/2, 444, weatherSummaryLine(data, condition), white)
	drawAlertPill(img, faces, CardWidth/2, 540, alertTitle)

	drawGlassCard(img, 52, 670, 796, 246, 46, card)
	drawText(img, faces.H2, 92, 746, tipTitle, white)
	for i, line := range splitCardLines(tipBody, 17) {
		if i >= 3 {
			break
		}
		drawText(img, faces.Body, 92, 812+i*56, line, softWhite)
	}

	drawHourlyForecastCard(img, faces, 52, 946, 796, 214, data, weatherKind)

	return img, nil
}
