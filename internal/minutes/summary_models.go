package minutes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// listSummaryModels fetches choices for the settings being edited without saving them.
func (a *App) listSummaryModels(w http.ResponseWriter, r *http.Request) {
	if !canManageCredentials(r) {
		fail(w, http.StatusForbidden, "请在运行声记的电脑上刷新模型列表")
		return
	}
	var input struct {
		Provider string  `json:"provider"`
		BaseURL  string  `json:"llm_url"`
		APIKey   *string `json:"llm_api_key"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	profile, ok := summaryProfile(input.Provider)
	if !ok || profile.ID == "claude" {
		fail(w, http.StatusBadRequest, "请选择支持刷新模型列表的摘要服务")
		return
	}
	if err := profile.validateBase(input.BaseURL); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var key string
	var err error
	if input.APIKey == nil {
		config := Settings{Provider: profile.ID, LLMURL: input.BaseURL}
		key, err = a.credential(config.summaryCredentialScope())
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		key = strings.TrimSpace(*input.APIKey)
		if !validAPIKey(key) {
			fail(w, http.StatusBadRequest, "该服务的 API Key 无效")
			return
		}
	}
	var fallback string
	if client, ok := a.ai.(*HTTPAI); ok {
		fallback = client.LLMKey
	}
	key, err = profile.apiKey(key, fallback)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := profile.listModels(ctx, input.BaseURL, key)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			fail(w, http.StatusGatewayTimeout, "获取模型列表超时")
		} else {
			fail(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	models = slices.DeleteFunc(models, func(id string) bool { return id == "" || len(id) > 200 })
	slices.Sort(models)
	respond(w, http.StatusOK, slices.Compact(models))
}

func (profile SummaryProfile) listModels(ctx context.Context, base, key string) ([]string, error) {
	if profile.ID == "bailian" {
		return listBailianModels(ctx, base, key)
	}
	address := strings.TrimSuffix(profile.endpoint(base), "/chat/completions") + "/models"
	switch profile.ID {
	case "ollama":
		address = endpoint(base, "/api/tags")
	case "siliconflow":
		address += "?sub_type=chat"
	case "tokenplus":
		return listTokenPlusModels(ctx, address, key)
	}
	var result struct {
		Data []struct {
			ID     string   `json:"id"`
			Domain string   `json:"domain"`
			Tasks  []string `json:"task_type"`
		} `json:"data"`
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := requestModelList(ctx, address, key, &result); err != nil {
		return nil, err
	}
	models := make([]string, 0, len(result.Data)+len(result.Models))
	if profile.ID == "ollama" && result.Models != nil {
		for _, model := range result.Models {
			name := strings.TrimSpace(model.Name)
			if name == "" {
				name = strings.TrimSpace(model.Model)
			}
			models = append(models, name)
		}
		return models, nil
	}
	if result.Data == nil {
		return nil, errors.New("模型服务未返回有效的模型列表")
	}
	for _, model := range result.Data {
		if profile.ID == "ark" && model.Domain != "" && model.Domain != "LLM" && model.Domain != "VLM" && !slices.Contains(model.Tasks, "TextGeneration") {
			continue
		}
		models = append(models, strings.TrimSpace(model.ID))
	}
	return models, nil
}

// listTokenPlusModels reads the project's paginated catalog of models that can summarize text.
func listTokenPlusModels(ctx context.Context, address, key string) ([]string, error) {
	models := []string{}
	for {
		var result struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Total int `json:"total_count"`
		}
		page := fmt.Sprintf("%s?input_modalities=text&output_modalities=text&limit=1000&offset=%d", address, len(models))
		if err := requestModelList(ctx, page, key, &result); err != nil {
			return nil, err
		}
		if result.Data == nil {
			return nil, errors.New("模型服务未返回有效的模型列表")
		}
		for _, model := range result.Data {
			models = append(models, strings.TrimSpace(model.ID))
		}
		if len(models) >= result.Total || len(result.Data) == 0 {
			return models, nil
		}
	}
}

// listBailianModels uses the native, paginated catalog on the configured region or workspace.
func listBailianModels(ctx context.Context, base, key string) ([]string, error) {
	base = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(base), "/"), "/compatible-mode/v1")
	models := []string{}
	for page := 1; ; page++ {
		var result struct {
			Success bool `json:"success"`
			Output  struct {
				Total  int `json:"total"`
				Models []struct {
					ID string `json:"model"`
				} `json:"models"`
			} `json:"output"`
		}
		address := fmt.Sprintf("%s/api/v1/models?capabilities=TG&page_size=100&page_no=%d", base, page)
		if err := requestModelList(ctx, address, key, &result); err != nil {
			return nil, err
		}
		if !result.Success {
			return nil, errors.New("百炼未返回有效的模型列表，请检查业务空间地址")
		}
		for _, model := range result.Output.Models {
			models = append(models, strings.TrimSpace(model.ID))
		}
		if len(models) >= result.Output.Total || len(result.Output.Models) == 0 {
			return models, nil
		}
	}
}

func requestModelList(ctx context.Context, address, key string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("模型列表地址无效")
	}
	bearer(req, key)
	return providerJSON(req, result)
}
