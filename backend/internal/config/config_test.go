package config

import (
	"testing"
	"time"
)

func TestLocalModelConfigDoesNotInheritPlatformKey(t *testing.T) {
	t.Setenv("AGENTARTS_API_URL", "https://old-platform.invalid")
	t.Setenv("AGENTARTS_API_KEY", "old-platform-key")
	t.Setenv("SHIELDAGENT_MULTI_AGENT_MODE", "true")
	for _, name := range []string{"SHIELDAGENT_TEXT_MODEL_URL", "SHIELDAGENT_TEXT_MODEL_KEY", "SHIELDAGENT_TEXT_MODEL_NAME", "SHIELDAGENT_MODEL_TIMEOUT"} {
		t.Setenv(name, "")
	}
	cfg := Load()
	if cfg.TextModelURL != "https://api.deepseek.com/chat/completions" || cfg.TextModelName != "deepseek-flash" || cfg.TextModelKey != "" || cfg.RequestTimeout != 35*time.Second {
		t.Fatalf("unexpected direct model defaults: url=%q name=%q keySet=%t timeout=%s", cfg.TextModelURL, cfg.TextModelName, cfg.TextModelKey != "", cfg.RequestTimeout)
	}
}

func TestIndependentMediaCredentialsAndCustomProvider(t *testing.T) {
	t.Setenv("SHIELDAGENT_TEXT_MODEL_URL", "https://text.invalid/chat/completions")
	t.Setenv("SHIELDAGENT_TEXT_MODEL_KEY", "text-key")
	t.Setenv("SHIELDAGENT_TEXT_MODEL_NAME", "custom-text")
	t.Setenv("SHIELDAGENT_VISION_MODEL_KEY", "vision-key")
	t.Setenv("SHIELDAGENT_AUDIO_MODEL_KEY", "audio-key")
	t.Setenv("SHIELDAGENT_AUDIO_MODEL_NAME", "custom-asr")
	t.Setenv("GROQ_API_KEY", "old-groq-key")
	t.Setenv("SHIELDAGENT_MODEL_TIMEOUT", "45s")
	cfg := Load()
	if cfg.TextModelKey != "text-key" || cfg.VisionModelKey != "vision-key" || cfg.AudioModelKey != "audio-key" || cfg.AudioModelName != "custom-asr" || cfg.TextModelName != "custom-text" || cfg.RequestTimeout != 45*time.Second {
		t.Fatal("model configuration did not preserve independent credentials and provider choice")
	}
}
