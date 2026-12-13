package main

import (
	"testing"

	"shieldagent/backend/internal/config"
)

func TestResolveMediaModelsReusesDeepSeekCredential(t *testing.T) {
	cfg := config.Config{
		TextModelURL:  "https://api.deepseek.com/chat/completions",
		TextModelKey:  "deepseek-key",
		TextModelName: "deepseek-flash",
		AudioModelURL: "https://api.groq.com/openai/v1/audio/transcriptions",
	}
	models := resolveMediaModels(cfg)
	if models.visionURL != cfg.TextModelURL || models.visionKey != cfg.TextModelKey || models.visionName != cfg.TextModelName {
		t.Fatalf("vision did not inherit DeepSeek credential: %#v", models)
	}
	if models.audioURL != "https://api.deepseek.com/v1/tools/asr" || models.audioKey != cfg.TextModelKey || models.audioName != "deepseek-asr" {
		t.Fatalf("audio did not select DeepSeek ASR: %#v", models)
	}
}

func TestResolveMediaModelsKeepsExplicitProviders(t *testing.T) {
	cfg := config.Config{
		TextModelURL:    "https://api.deepseek.com/chat/completions",
		TextModelKey:    "deepseek-key",
		TextModelName:   "deepseek-flash",
		VisionModelURL:  "https://vision.invalid/chat/completions",
		VisionModelKey:  "vision-key",
		VisionModelName: "vision-model",
		AudioModelURL:   "https://audio.invalid/v1/audio/transcriptions",
		AudioModelKey:   "audio-key",
		AudioModelName:  "whisper-large-v3",
	}
	models := resolveMediaModels(cfg)
	if models.visionURL != cfg.VisionModelURL || models.visionKey != cfg.VisionModelKey || models.visionName != cfg.VisionModelName {
		t.Fatalf("explicit vision config was overwritten: %#v", models)
	}
	if models.audioURL != cfg.AudioModelURL || models.audioKey != cfg.AudioModelKey || models.audioName != cfg.AudioModelName {
		t.Fatalf("explicit audio config was overwritten: %#v", models)
	}
}

func TestResolveMediaModelsDoesNotBorrowFromNonDeepSeek(t *testing.T) {
	cfg := config.Config{
		TextModelURL:  "https://text.invalid/chat/completions",
		TextModelKey:  "text-key",
		TextModelName: "text-only",
	}
	models := resolveMediaModels(cfg)
	if models.visionURL != "" || models.visionKey != "" || models.visionName != "" {
		t.Fatalf("text-only provider inherited vision credential: %#v", models)
	}
	if models.audioKey != "" {
		t.Fatalf("text-only provider inherited audio credential: %#v", models)
	}
}
