package openai

import (
	"fmt"
	"strings"
	"time"
)

const (
	defaultProviderName    = "openai"
	defaultEndpoint        = "https://api.openai.com/v1"
	defaultTimeout         = 3 * time.Minute
	maxTimeout             = 9 * time.Minute
	defaultMaxOutputTokens = int64(8192)
	defaultMaxConcurrency  = 4
)

// Config 描述 OpenAI ChatCompletions 兼容接口的运行配置。
type Config struct {
	ProviderName    string
	Endpoint        string
	Model           string
	Timeout         time.Duration
	MaxOutputTokens int64
	MaxConcurrency  int
	ReasoningEffort string
	EnableThinking  *bool
}

func (c *Config) normalize() error {
	c.ProviderName = strings.ToLower(strings.TrimSpace(c.ProviderName))
	if c.ProviderName == "" {
		c.ProviderName = defaultProviderName
	}
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	if c.Endpoint == "" {
		c.Endpoint = defaultEndpoint
	}
	c.Model = strings.TrimSpace(c.Model)
	if c.Model == "" {
		return fmt.Errorf("AI model is required")
	}
	if c.Timeout <= 0 {
		c.Timeout = defaultTimeout
	}
	if c.Timeout > maxTimeout {
		return fmt.Errorf("AI timeout cannot exceed %s", maxTimeout)
	}
	if c.MaxOutputTokens <= 0 {
		c.MaxOutputTokens = defaultMaxOutputTokens
	}
	if c.MaxConcurrency <= 0 {
		c.MaxConcurrency = defaultMaxConcurrency
	}
	c.ReasoningEffort = strings.ToLower(strings.TrimSpace(c.ReasoningEffort))
	if !validReasoningEffort(c.ReasoningEffort) {
		return fmt.Errorf("unsupported reasoning effort: %s", c.ReasoningEffort)
	}
	return nil
}

func validReasoningEffort(value string) bool {
	switch value {
	case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}
