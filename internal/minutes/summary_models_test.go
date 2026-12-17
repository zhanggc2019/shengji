package minutes

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type modelListTransport func(*http.Request) (*http.Response, error)

func (f modelListTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestSummaryModelDiscovery(t *testing.T) {
	app, err := Open(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	handler := app.Handler(nil, true)
	const modelsPath = "/api/summary/models"
	client := providerHTTP
	t.Cleanup(func() { providerHTTP = client })
	const openaiList = `{"data":[{"id":"new-model"},{"id":"alternate-model"},{"id":"new-model"}]}`
	for _, tc := range []struct {
		provider, base, address, payload string
		want                             []string
	}{
		{"ollama", "http://localhost:11434", "http://localhost:11434/api/tags", `{"models":[{"name":"new-model"},{"model":"alternate-model"}]}`, []string{"alternate-model", "new-model"}},
		{"openai", "https://compatible.example/v1/", "https://compatible.example/v1/models", openaiList, []string{"alternate-model", "new-model"}},
		{"deepseek", "", "https://api.deepseek.com/models", openaiList, []string{"alternate-model", "new-model"}},
		{"zhipu", "", "https://open.bigmodel.cn/api/paas/v4/models", openaiList, []string{"alternate-model", "new-model"}},
		{"siliconflow", "https://unrelated.example", "https://api.siliconflow.cn/v1/models?sub_type=chat", openaiList, []string{"alternate-model", "new-model"}},
		{"bailian", "https://workspace.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/", "https://workspace.cn-beijing.maas.aliyuncs.com/api/v1/models?capabilities=TG&page_size=100", `{"success":true,"output":{"total":2,"models":[{"model":"new-model"}]}}`, []string{"alternate-model", "new-model"}},
		{"ark", "", "https://ark.cn-beijing.volces.com/api/v3/models", `{"data":[{"id":"new-model","domain":"VLM"},{"id":"image-model","domain":"ImageGeneration"}]}`, []string{"new-model"}},
		{"tokenplus", "", "https://api.tokenplus.cn/v1/models?input_modalities=text&output_modalities=text&limit=1000", `{"data":[{"id":"publisher/new-model"}],"total_count":2}`, []string{"publisher/alternate-model", "publisher/new-model"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			requests := 0
			providerHTTP = &http.Client{Transport: modelListTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				address, payload := tc.address, tc.payload
				switch tc.provider {
				case "bailian":
					if requests == 1 {
						address += "&page_no=1"
					} else {
						address += "&page_no=2"
						payload = `{"success":true,"output":{"total":2,"models":[{"model":"alternate-model"}]}}`
					}
				case "tokenplus":
					if requests == 1 {
						address += "&offset=0"
					} else {
						address += "&offset=1"
						payload = `{"data":[{"id":"publisher/alternate-model"}],"total_count":2}`
					}
				}
				if r.Method != http.MethodGet || r.URL.String() != address || r.Header.Get("Authorization") != "Bearer draft-key" {
					t.Errorf("unexpected provider request: %s %s", r.Method, r.URL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
			})}
			var models []string
			body := map[string]string{"provider": tc.provider, "llm_url": tc.base, "llm_api_key": "draft-key"}
			if err := json.Unmarshal(call(t, handler, http.MethodPost, modelsPath, body, http.StatusOK), &models); err != nil || !slices.Equal(models, tc.want) {
				t.Fatalf("model list: %v, %v", models, err)
			}
		})
	}

	credential := "saved-key"
	providerHTTP = &http.Client{Transport: modelListTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+credential {
			t.Error("model discovery used the wrong credential")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(openaiList))}, nil
	})}
	settings := struct {
		Settings
		APIKey string `json:"llm_api_key"`
	}{defaultSettings, credential}
	settings.Provider = "siliconflow"
	settings.LLMModel = "custom/model"
	call(t, handler, http.MethodPut, "/api/settings", settings, http.StatusOK)
	call(t, handler, http.MethodPost, modelsPath, map[string]string{"provider": "siliconflow"}, http.StatusOK)
	credential = "environment-key"
	t.Setenv("SHENGJI_SILICONFLOW_API_KEY", credential)
	call(t, handler, http.MethodPost, modelsPath, map[string]string{"provider": "siliconflow", "llm_api_key": ""}, http.StatusOK)
	call(t, handler, http.MethodPost, modelsPath, map[string]string{"provider": "bailian", "llm_url": "https://example.com/compatible-mode/v1"}, http.StatusBadRequest)

	lan := httptest.NewRequest(http.MethodPost, "http://192.168.1.10"+modelsPath, strings.NewReader(`{"provider":"siliconflow"}`))
	lan.RemoteAddr = "192.168.1.20:55000"
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, lan)
	if res.Code != http.StatusForbidden {
		t.Fatalf("LAN model discovery status: %d", res.Code)
	}
}
