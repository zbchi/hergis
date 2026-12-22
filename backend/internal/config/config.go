package config

import (
	"os"
	"time"
)

// Config contains environment-based settings for the development server.
// Secrets are intentionally not stored in the repository.
type Config struct {
	Addr             string
	DataDir          string
	MySQLDSN         string
	MemoryURL        string
	MemoryToken      string
	CaseToolKey      string
	CaseHandleSecret string
	AudioModelKey    string
	AudioModelURL    string
	TextModelURL     string
	TextModelKey     string
	TextModelName    string
	VisionModelURL   string
	VisionModelKey   string
	VisionModelName  string
	AudioModelName   string
	KnowledgeDir     string
	RequestTimeout   time.Duration
	AudioTimeout     time.Duration
	CORSAllowOrigin  string
	SecureCookies    bool
}

func Load() Config {
	return Config{
		Addr:             getEnv("SHIELDAGENT_ADDR", ":8080"),
		DataDir:          getEnv("SHIELDAGENT_DATA_DIR", "data"),
		MySQLDSN:         os.Getenv("SHIELDAGENT_MYSQL_DSN"),
		MemoryURL:        os.Getenv("SHIELDAGENT_MEMORY_URL"),
		MemoryToken:      os.Getenv("SHIELDAGENT_MEMORY_TOKEN"),
		CaseToolKey:      os.Getenv("SHIELDAGENT_CASE_TOOL_KEY"),
		CaseHandleSecret: os.Getenv("SHIELDAGENT_CASE_HANDLE_SECRET"),
		AudioModelKey:    getEnv("SHIELDAGENT_AUDIO_MODEL_KEY", os.Getenv("GROQ_API_KEY")),
		AudioModelURL:    getEnv("SHIELDAGENT_AUDIO_MODEL_URL", getEnv("GROQ_API_URL", "https://api.groq.com/openai/v1/audio/transcriptions")),
		TextModelURL:     getEnv("SHIELDAGENT_TEXT_MODEL_URL", "https://api.deepseek.com/chat/completions"),
		TextModelKey:     os.Getenv("SHIELDAGENT_TEXT_MODEL_KEY"),
		TextModelName:    getEnv("SHIELDAGENT_TEXT_MODEL_NAME", "deepseek-flash"),
		VisionModelURL:   os.Getenv("SHIELDAGENT_VISION_MODEL_URL"),
		VisionModelKey:   os.Getenv("SHIELDAGENT_VISION_MODEL_KEY"),
		VisionModelName:  os.Getenv("SHIELDAGENT_VISION_MODEL_NAME"),
		AudioModelName:   getEnv("SHIELDAGENT_AUDIO_MODEL_NAME", "whisper-large-v3-turbo"),
		KnowledgeDir:     getEnv("SHIELDAGENT_KNOWLEDGE_DIR", "../knowledge_base/agentarts"),
		RequestTimeout:   getDuration("SHIELDAGENT_MODEL_TIMEOUT", 35*time.Second),
		AudioTimeout:     getDuration("SHIELDAGENT_AUDIO_MODEL_TIMEOUT", 2*time.Minute),
		CORSAllowOrigin:  getEnv("SHIELDAGENT_CORS_ALLOW_ORIGIN", "http://localhost:5173"),
		SecureCookies:    os.Getenv("SHIELDAGENT_SECURE_COOKIES") == "true",
	}
}

func getEnv(name, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	return value
}

func getDuration(name string, fallback time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}

	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return fallback
	}
	return duration
}
