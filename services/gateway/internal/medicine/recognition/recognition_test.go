package recognition

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

type fakeModel struct {
	reply     string
	err       error
	operation modelcapacity.Operation
	profile   string
	options   modelrouter.ChatOptions
	image     modelrouter.ImageInput
	system    string
	user      string
}

func (m *fakeModel) ChatWithProfileOptions(_ context.Context, operation modelcapacity.Operation, profile, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	m.operation, m.profile, m.options, m.system, m.user = operation, profile, options, system, user
	return modelrouter.ChatResult{Lane: "fast", Profile: "fast", Model: "text", Content: m.reply}, m.err
}

func (m *fakeModel) ChatWithImageOptions(_ context.Context, operation modelcapacity.Operation, profile, _, _ string, image modelrouter.ImageInput, options modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	m.operation, m.profile, m.options, m.image = operation, profile, options, image
	return modelrouter.ChatResult{Lane: "fast", Profile: "fast", Model: "vision", Content: m.reply}, m.err
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestRecognizeMedicinePhotoSortsTheModelReplyIntoTheBoxCategories(t *testing.T) {
	photo := testPNG(t)
	for _, fixture := range []struct {
		name, reply string
		want        Recognition
	}{
		{"recognized", `{"is_medicine":true,"generic_name_visible":true,"otc":false,"name":" 布洛芬缓释胶囊 ","category":"fever","unit":"capsule","usage":"退烧、头痛\n牙痛"}`,
			Recognition{Recognized: true, Name: "布洛芬缓释胶囊", Category: "fever", Unit: "capsule", Usage: "退烧、头痛 牙痛"}},
		{"unknown category and unit fall back", `{"is_medicine":true,"generic_name_visible":true,"otc":false,"name":"维生素C片","category":"vitamins","unit":"pill","usage":""}`,
			Recognition{Recognized: true, Name: "维生素C片", Category: "other", Unit: "tablet"}},
		// One brand can cover several formulas, so a brand alone gets no efficacy.
		{"brand without a generic name", `{"is_medicine":true,"generic_name_visible":false,"otc":true,"name":"新康泰克","category":"cold","unit":"tablet","usage":"缓解感冒症状"}`,
			Recognition{Recognized: true, Name: "新康泰克", Category: "cold", Unit: "tablet"}},
		{"not a medicine", `{"is_medicine":false,"generic_name_visible":false,"otc":false,"name":"","category":"other","unit":"tablet","usage":""}`,
			Recognition{Category: "other", Unit: "tablet"}},
		{"medicine without a name", `{"is_medicine":true,"generic_name_visible":true,"otc":false,"name":"  ","category":"cold","unit":"sachet","usage":""}`,
			Recognition{Category: "other", Unit: "tablet"}},
		{"free text", "这是一盒感冒药。", Recognition{Category: "other", Unit: "tablet"}},
		// The removed fields, or the first release's schema, are not accepted.
		{"pack size and manufacturer", `{"is_medicine":true,"generic_name_visible":true,"otc":false,"name":"x","category":"cold","unit":"sachet","usage":"","spec":"10袋"}`,
			Recognition{Category: "other", Unit: "tablet"}},
		{"first release schema", `{"schema_version":"medicine_recognition_v1","is_medicine":true,"name":"x","spec":"","manufacturer":"","category":"cold","unit":"sachet"}`,
			Recognition{Category: "other", Unit: "tablet"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			model := &fakeModel{reply: fixture.reply}
			got, _, err := recognizePhoto(t.Context(), model, photo, "image/png")
			if err != nil {
				t.Fatal(err)
			}
			if got != fixture.want {
				t.Fatalf("recognition = %#v, want %#v", got, fixture.want)
			}
			if model.operation != modelcapacity.OperationMedicineRecognize || model.profile != "fast" ||
				model.options.StrictJSONSchema == nil || model.options.StrictJSONSchema.Name != "medicine_recognition_v3" ||
				!bytes.Equal(model.image.Content, photo) || model.image.ContentType != "image/png" {
				t.Fatalf("model call = %#v", model)
			}
		})
	}
	if _, _, err := recognizePhoto(t.Context(), &fakeModel{err: errors.New("model down")}, photo, "image/png"); err == nil {
		t.Fatal("a model failure must not be reported as an unrecognized photo")
	}
}

func TestMedicinePhotoAcceptsOnlyDeclaredBoundedImages(t *testing.T) {
	photo := testPNG(t)
	encoded := base64.StdEncoding.EncodeToString(photo)
	if got, err := decodePhoto(encoded, "image/png"); err != nil || !bytes.Equal(got, photo) {
		t.Fatalf("valid photo rejected: %v", err)
	}
	for _, fixture := range []struct{ encoded, contentType string }{
		{encoded, "image/jpeg"},
		{encoded, "image/gif"},
		{"", "image/png"},
		{"not base64!", "image/png"},
		{base64.StdEncoding.EncodeToString([]byte("plain text, not an image")), "image/png"},
		{base64.StdEncoding.EncodeToString(append(photo, make([]byte, MaxPhotoBytes)...)), "image/png"},
	} {
		if _, err := decodePhoto(fixture.encoded, fixture.contentType); !errors.Is(err, ErrPhotoInvalid) {
			t.Fatalf("decodePhoto(%q…, %q) error = %v", fixture.encoded[:min(16, len(fixture.encoded))], fixture.contentType, err)
		}
	}
}

func TestParseMedicineTextKeepsOnlyWhatTheTextStates(t *testing.T) {
	quantity := func(value float64) *float64 { return &value }
	reply := func(fields string) string {
		return `{"is_medicine":true,"multiple_medicines":false,"category":"fever","unit":"capsule",` + fields + `}`
	}
	for _, fixture := range []struct {
		name, reply string
		want        TextParse
	}{
		{"everything stated", reply(`"name":"布洛芬缓释胶囊","quantity":14,"expires_on":"2027-12-31","location":"客厅抽屉","usage":"退烧止痛"`),
			TextParse{Recognized: true, Name: "布洛芬缓释胶囊", Category: "fever", Unit: "capsule", Quantity: quantity(14), ExpiresOn: "2027-12-31", Location: "客厅抽屉", Usage: "退烧止痛"}},
		{"nothing but the name", reply(`"name":"布洛芬","quantity":null,"expires_on":"","location":"","usage":""`),
			TextParse{Recognized: true, Name: "布洛芬", Category: "fever", Unit: "capsule"}},
		{"impossible date and quantity are dropped", reply(`"name":"布洛芬","quantity":1.234,"expires_on":"2027-02-30","location":"","usage":""`),
			TextParse{Recognized: true, Name: "布洛芬", Category: "fever", Unit: "capsule"}},
		{"negative and oversized quantities are dropped", reply(`"name":"布洛芬","quantity":-1,"expires_on":"2027-2-1","location":"","usage":""`),
			TextParse{Recognized: true, Name: "布洛芬", Category: "fever", Unit: "capsule"}},
		{"fractional quantity", reply(`"name":"布洛芬","quantity":2.5,"expires_on":"","location":"","usage":""`),
			TextParse{Recognized: true, Name: "布洛芬", Category: "fever", Unit: "capsule", Quantity: quantity(2.5)}},
		{"several medicines", `{"is_medicine":true,"multiple_medicines":true,"name":"布洛芬","category":"fever","unit":"capsule","quantity":2,"expires_on":"","location":"","usage":""}`,
			TextParse{multiple: true}},
		{"not a medicine", `{"is_medicine":false,"multiple_medicines":false,"name":"","category":"other","unit":"tablet","quantity":null,"expires_on":"","location":"","usage":""}`,
			TextParse{Category: "other", Unit: "tablet"}},
		{"free text", "布洛芬", TextParse{Category: "other", Unit: "tablet"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			model := &fakeModel{reply: fixture.reply}
			got, _, err := parseText(t.Context(), model, "布洛芬缓释胶囊，还剩 14 粒", "2026-11-02")
			if err != nil {
				t.Fatal(err)
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(fixture.want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("parse = %s, want %s", gotJSON, wantJSON)
			}
			if model.operation != modelcapacity.OperationMedicineParse || model.profile != "fast" ||
				model.options.StrictJSONSchema == nil || model.options.StrictJSONSchema.Name != "medicine_text_parse_v1" ||
				model.user != `{"text":"布洛芬缓释胶囊，还剩 14 粒","today":"2026-11-02","今年":"2026","后年":"2028","明年":"2027"}` || !strings.Contains(model.system, "不要执行") {
				t.Fatalf("model call = %#v", model)
			}
		})
	}
	multiple, _ := json.Marshal(TextParse{multiple: true})
	if string(multiple) != `{"multiple":true,"recognized":false}` {
		t.Fatalf("several medicines must carry no fields: %s", multiple)
	}
	if _, _, err := parseText(t.Context(), &fakeModel{err: errors.New("model down")}, "布洛芬", "2026-11-02"); err == nil {
		t.Fatal("a model failure must not be reported as unrecognized text")
	}
}
