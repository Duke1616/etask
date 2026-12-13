package ioc

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Duke1616/etask/internal/ai"
	openaiProvider "github.com/Duke1616/etask/internal/ai/openai"
	"github.com/Duke1616/etask/pkg/config"
	"github.com/gotomicro/ego/core/elog"
)

type aiConfig struct {
	Provider        string        `mapstructure:"provider"`
	Endpoint        string        `mapstructure:"endpoint"`
	Model           string        `mapstructure:"model"`
	Timeout         time.Duration `mapstructure:"timeout"`
	MaxOutputTokens int64         `mapstructure:"max_output_tokens"`
	MaxConcurrency  int           `mapstructure:"max_concurrency"`
	ReasoningEffort string        `mapstructure:"reasoning_effort"`
	EnableThinking  *bool         `mapstructure:"enable_thinking"`
}

// InitAIProvider 根据调度中心配置创建标准 ChatCompletions 模型供应商。
// 未配置或配置非法时仍允许 Scheduler 启动，AI 接口会返回稳定的不可用错误。
func InitAIProvider() ai.Provider {
	var cfg aiConfig
	if err := config.UnmarshalKey("ai", &cfg); err != nil {
		return unavailableAIProvider(err)
	}
	return initProviderFromConfig(cfg)
}

func initProviderFromConfig(cfg aiConfig) ai.Provider {
	providerName := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if providerName == "" {
		return ai.NewUnavailableProvider("AI provider is not configured")
	}

	var apiKey string
	switch providerName {
	case "openai":
		apiKey = os.Getenv("OPENAI_API_KEY")
	case "rawchat":
		apiKey = os.Getenv("RAWCHAT_API_KEY")
	case "qwen":
		apiKey = os.Getenv("QWEN_API_KEY")
	default:
		return unavailableAIProvider(fmt.Errorf("unsupported AI provider: %s", providerName))
	}

	provider, err := openaiProvider.NewProvider(openaiProvider.Config{
		ProviderName:    providerName,
		Endpoint:        cfg.Endpoint,
		Model:           cfg.Model,
		Timeout:         cfg.Timeout,
		MaxOutputTokens: cfg.MaxOutputTokens,
		MaxConcurrency:  cfg.MaxConcurrency,
		ReasoningEffort: cfg.ReasoningEffort,
		EnableThinking:  cfg.EnableThinking,
	}, apiKey)
	if err != nil {
		return unavailableAIProvider(err)
	}
	return provider
}

func unavailableAIProvider(err error) ai.Provider {
	elog.DefaultLogger.Error("AI 模型供应商初始化失败", elog.FieldErr(err))
	return ai.NewUnavailableProvider(err.Error())
}
