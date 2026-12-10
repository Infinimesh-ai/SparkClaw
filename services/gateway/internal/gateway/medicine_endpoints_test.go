package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine/recognition"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func medicineTestPNG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestRecognizeMedicineEndpointUsesTheFastVisionLane(t *testing.T) {
	var modelRequest map[string]any
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&modelRequest); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{
			"content": `{"is_medicine":true,"generic_name_visible":true,"otc":false,"name":"蒙脱石散","category":"digestive","unit":"sachet","usage":"腹泻"}`,
		}}}})
	}))
	defer model.Close()
	cfg := configtest.MustLoadDefault()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL = model.URL
	server := &Server{models: modelrouter.New(cfg)}
	post := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		server.recognizeMedicine(recorder, httptest.NewRequest(http.MethodPost, "/api/medicine/recognize", strings.NewReader(body)))
		return recorder
	}

	response := post(`{"image":"` + base64.StdEncoding.EncodeToString(medicineTestPNG(t)) + `","content_type":"image/png"}`)
	var got recognition.Recognition
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &got) != nil ||
		got != (recognition.Recognition{Recognized: true, Name: "蒙脱石散", Category: "digestive", Unit: "sachet", Usage: "腹泻"}) {
		t.Fatalf("response = %d %s", response.Code, response.Body)
	}
	format, _ := modelRequest["response_format"].(map[string]any)
	if format["type"] != "json_schema" || !strings.Contains(response.Body.String(), "digestive") {
		t.Fatalf("model request = %#v", modelRequest)
	}

	for _, body := range []string{`{}`, `{"image":"","content_type":"image/png"}`, `{"image":"aGVsbG8=","content_type":"image/png","owner_id":"other"}`, `not json`} {
		if response := post(body); response.Code != http.StatusBadRequest {
			t.Fatalf("%s → %d %s", body, response.Code, response.Body)
		}
	}

	model.Close()
	if response := post(`{"image":"` + base64.StdEncoding.EncodeToString(medicineTestPNG(t)) + `","content_type":"image/png"}`); response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "medicine_recognition_unavailable") {
		t.Fatalf("unavailable model → %d %s", response.Code, response.Body)
	}
}

func TestParseMedicineEndpointValidatesTheSentence(t *testing.T) {
	var modelRequest map[string]any
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&modelRequest); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{
			"content": `{"is_medicine":true,"multiple_medicines":false,"name":"蒙脱石散","category":"digestive","unit":"sachet","quantity":6,"expires_on":"2027-06-30","location":"","usage":"腹泻"}`,
		}}}})
	}))
	defer model.Close()
	cfg := configtest.MustLoadDefault()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL = model.URL
	server := &Server{models: modelrouter.New(cfg)}
	post := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		server.parseMedicine(recorder, httptest.NewRequest(http.MethodPost, "/api/medicine/parse", strings.NewReader(body)))
		return recorder
	}

	response := post(`{"text":"  蒙脱石散还有 6 袋，明年六月到期 ","today":"2026-11-02"}`)
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) !=
		`{"recognized":true,"name":"蒙脱石散","category":"digestive","unit":"sachet","quantity":6,"expires_on":"2027-06-30","location":"","usage":"腹泻"}` {
		t.Fatalf("response = %d %s", response.Code, response.Body)
	}
	format, _ := modelRequest["response_format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Fatalf("model request = %#v", modelRequest)
	}

	for _, body := range []string{`{}`, `{"text":"   ","today":"2026-11-02"}`, `{"text":"` + strings.Repeat("药", 501) + `","today":"2026-11-02"}`,
		`{"text":"布洛芬\n两盒","today":"2026-11-02"}`, `{"text":"布洛芬","today":"2026-02-30"}`, `{"text":"布洛芬"}`,
		`{"text":"布洛芬","today":"2026-11-02","owner_id":"other"}`, `not json`} {
		if response := post(body); response.Code != http.StatusBadRequest {
			t.Fatalf("%s → %d %s", body, response.Code, response.Body)
		}
	}
	if response := post(`{"text":"` + strings.Repeat("药", 500) + `","today":"2026-11-02"}`); response.Code != http.StatusOK {
		t.Fatalf("500 characters must be accepted: %d %s", response.Code, response.Body)
	}

	model.Close()
	if response := post(`{"text":"布洛芬","today":"2026-11-02"}`); response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "medicine_parse_unavailable") {
		t.Fatalf("unavailable model → %d %s", response.Code, response.Body)
	}
}
