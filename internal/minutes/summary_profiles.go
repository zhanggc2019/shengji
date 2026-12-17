package minutes

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/zhanggc2019/shengji/internal/configenv"
)

// SummaryProfile describes the settings form and the provider's API target.
type SummaryProfile struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	BaseURL      string `json:"base_url,omitempty"`
	DefaultModel string `json:"default_model,omitempty"`
	KeyEnv       string `json:"key_env,omitempty"`
	url          string
}

var summaryProfiles = []SummaryProfile{
	{ID: "ollama", Name: "Ollama", BaseURL: defaultSettings.LLMURL, DefaultModel: defaultSettings.LLMModel},
	{ID: "deepseek", Name: "DeepSeek", DefaultModel: "deepseek-flash",
		KeyEnv: "SHENGJI_DEEPSEEK_API_KEY", url: "https://api.deepseek.com/chat/completions"},
	{ID: "zhipu", Name: "智谱",
		KeyEnv: "SHENGJI_ZHIPU_API_KEY", url: "https://open.bigmodel.cn/api/paas/v4/chat/completions"},
	{ID: "siliconflow", Name: "硅基流动",
		KeyEnv: "SHENGJI_SILICONFLOW_API_KEY", url: "https://api.siliconflow.cn/v1/chat/completions"},
	{ID: "bailian", Name: "阿里云百炼", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		KeyEnv: "SHENGJI_BAILIAN_API_KEY"},
	{ID: "ark", Name: "火山方舟",
		KeyEnv: "SHENGJI_ARK_API_KEY", url: "https://ark.cn-beijing.volces.com/api/v3/chat/completions"},
	{ID: "tokenplus", Name: "TokenPlus",
		KeyEnv: "SHENGJI_TOKENPLUS_API_KEY", url: "https://api.tokenplus.cn/v1/chat/completions"},
	{ID: "openai", Name: "OpenAI 兼容"},
}

// summaryProfile finds the same provider used by the settings dialog and API client.
func summaryProfile(id string) (SummaryProfile, bool) {
	// Existing installations and queued jobs may still use a retired custom endpoint.
	if id == "claude" {
		return SummaryProfile{ID: id}, true
	}
	for _, profile := range summaryProfiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return SummaryProfile{}, false
}

func (profile SummaryProfile) apiKey(key, fallback string) (string, error) {
	if key != "" {
		return key, nil
	}
	if profile.KeyEnv == "" {
		return fallback, nil
	}
	if key = strings.TrimSpace(configenv.Get(profile.KeyEnv)); key == "" {
		return "", fmt.Errorf("请在「模型设置」填写 %s 的 API Key", profile.Name)
	}
	return key, nil
}

func (profile SummaryProfile) validateBase(base string) error {
	if profile.url != "" {
		return nil
	}
	if !validProviderBase(base) {
		return errors.New("服务地址须为 http:// 或 https:// 的基础地址")
	}
	if profile.ID == "bailian" {
		parsed, _ := url.Parse(strings.TrimSpace(base))
		host := strings.ToLower(parsed.Hostname())
		switch host {
		case "dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com", "dashscope-us.aliyuncs.com", "cn-hongkong.dashscope.aliyuncs.com":
		default:
			if !strings.HasSuffix(host, ".maas.aliyuncs.com") {
				return errors.New("请填写阿里云百炼的官方服务地址")
			}
		}
		if parsed.Scheme != "https" || parsed.Port() != "" || strings.TrimRight(parsed.EscapedPath(), "/") != "/compatible-mode/v1" {
			return errors.New("百炼服务地址须为以 /compatible-mode/v1 结尾的 HTTPS 基础地址")
		}
	}
	return nil
}

// endpoint resolves the API URL for a preset or previously configured provider.
func (profile SummaryProfile) endpoint(base string) string {
	if profile.url != "" {
		return profile.url
	}
	switch profile.ID {
	case "ollama":
		return endpoint(base, "/api/chat")
	case "claude":
		return endpoint(base, "/v1/messages")
	default:
		return endpoint(base, "/v1/chat/completions")
	}
}
