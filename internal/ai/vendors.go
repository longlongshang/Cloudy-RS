package ai

// Protocol selects the API spoken at a vendor's base URL.
type Protocol string

const (
	OpenAI    Protocol = "openai"
	Anthropic Protocol = "anthropic"
	Gemini    Protocol = "gemini"
)

// Vendor describes an API and the model IDs offered as presets.
type Vendor struct {
	ID       string
	Name     string
	Protocol Protocol
	BaseURL  string
	Models   []string
}

// Vendors returns the built-in presets in settings order.
func Vendors() []Vendor {
	return []Vendor{
		{ID: "deepseek", Name: "DeepSeek（深度求索）", Protocol: OpenAI, BaseURL: "https://api.deepseek.com", Models: []string{"deepseek-flash", "deepseek-v4-pro"}},
		{ID: "dashscope", Name: "通义千问", Protocol: OpenAI, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Models: []string{"qwen3.8-flash", "qwen3.7-plus", "qwen3.6-plus"}},
		{ID: "moonshot", Name: "Kimi（月之暗面）", Protocol: OpenAI, BaseURL: "https://api.moonshot.cn/v1", Models: []string{"kimi-k3", "kimi-k3.1-pro"}},
		{ID: "zhipu", Name: "智谱", Protocol: OpenAI, BaseURL: "https://open.bigmodel.cn/api/paas/v4", Models: []string{"glm-5.2", "glm-4.6v"}},
		{ID: "doubao", Name: "豆包（火山方舟）", Protocol: OpenAI, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Models: []string{"doubao-seed-2-1-lite-260915", "doubao-seed-2-0-lite-260428", "doubao-seed-2-0-mini-260428"}},
		{ID: "siliconflow", Name: "硅基流动", Protocol: OpenAI, BaseURL: "https://api.siliconflow.cn/v1", Models: []string{"Qwen/Qwen3.6-35B-A3B", "deepseek-ai/DeepSeek-V3.2"}},
		{ID: "openrouter", Name: "OpenRouter", Protocol: OpenAI, BaseURL: "https://openrouter.ai/api/v1", Models: []string{"deepseek/deepseek-v4.1-flash-1017", "qwen/qwen3.8-flash"}},
		{ID: "openai", Name: "OpenAI", Protocol: OpenAI, BaseURL: "https://api.openai.com/v1", Models: []string{"gpt-5.4-mini", "gpt-5.6-terra", "gpt-5.4"}},
		{ID: "anthropic", Name: "Claude（Anthropic）", Protocol: Anthropic, BaseURL: "https://api.anthropic.com/v1", Models: []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5"}},
		{ID: "gemini", Name: "Gemini（谷歌）", Protocol: Gemini, BaseURL: "https://generativelanguage.googleapis.com/v1beta", Models: []string{"gemini-3.5-flash-lite", "gemini-3.5-flash", "gemini-3.6-flash"}},
	}
}
