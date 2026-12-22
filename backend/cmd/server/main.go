package main

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"

	"shieldagent/backend/internal/auth"
	"shieldagent/backend/internal/casememory"
	"shieldagent/backend/internal/cases"
	"shieldagent/backend/internal/config"
	"shieldagent/backend/internal/groq"
	"shieldagent/backend/internal/httpapi"
	"shieldagent/backend/internal/knowledge"
	"shieldagent/backend/internal/textmodel"
)

func main() {
	if err := loadDotEnv(); err != nil {
		log.Fatalf("load .env: %v", err)
	}

	cfg := config.Load()

	var caseStore *cases.Store
	var err error
	if cfg.MySQLDSN != "" {
		caseStore, err = cases.NewMySQLStore(cfg.MySQLDSN, cfg.DataDir)
	} else {
		caseStore, err = cases.NewStore(cfg.DataDir)
	}
	if err != nil {
		log.Fatal("initialize case store failed; check MySQL connectivity and data directory")
	}
	defer caseStore.Close()
	media := resolveMediaModels(cfg)
	transcriber := groq.NewClient(media.audioKey, media.audioURL, cfg.AudioTimeout)
	transcriber.SetAudioModel(media.audioName)
	riskModel := textmodel.NewClient(cfg.TextModelURL, cfg.TextModelKey, cfg.TextModelName, cfg.RequestTimeout)
	visionModel := textmodel.NewClient(media.visionURL, media.visionKey, media.visionName, cfg.RequestTimeout)
	knowledgeDir := cfg.KnowledgeDir
	if _, err := os.Stat(knowledgeDir); os.IsNotExist(err) && knowledgeDir == "../knowledge_base/agentarts" {
		knowledgeDir = filepath.Join("knowledge_base", "agentarts")
	}
	index, err := knowledge.Load(knowledgeDir)
	if err != nil {
		log.Fatalf("initialize local knowledge: %v", err)
	}
	server := httpapi.NewLocalServer(riskModel, cfg.CORSAllowOrigin, caseStore, transcriber, index)
	server.SetCaseMemory(casememory.NewClient(cfg.MemoryURL, cfg.MemoryToken))
	accounts, err := auth.NewStore(cfg.DataDir)
	if err != nil {
		log.Fatal("initialize account store failed; check account data and directory permissions")
	}
	server.SetAuthStore(accounts)
	server.SetEvidenceAnalyzer(&textmodel.EvidenceAnalyzer{Text: riskModel, Vision: visionModel})
	server.SetSecureCookies(cfg.SecureCookies)
	if cfg.CaseToolKey != "" || cfg.CaseHandleSecret != "" {
		if err := server.ConfigureCaseTools(cfg.CaseToolKey, cfg.CaseHandleSecret); err != nil {
			log.Fatal("initialize case evidence tool failed; check tool secrets")
		}
	}
	log.Printf("Hergis backend listening on %s", cfg.Addr)
	log.Printf("Agent runtime: local; knowledge documents: %d", index.Len())
	log.Printf("Speech recognition configured: %t", transcriber.Configured())
	log.Printf("Vision model configured: %t", visionModel.Configured())
	log.Printf("Backend risk text model configured: %t", riskModel.Configured())
	log.Printf("Case memory configured: %t", cfg.MemoryURL != "")
	if err := http.ListenAndServe(cfg.Addr, server.Handler()); err != nil {
		log.Fatal(err)
	}
}

type mediaModels struct {
	visionURL, visionKey, visionName string
	audioURL, audioKey, audioName    string
}

// resolveMediaModels lets a DeepSeek text credential serve image and audio
// tasks without a second provider. Explicit vision/audio settings always win;
// text-only providers never inherit these fallbacks.
func resolveMediaModels(cfg config.Config) mediaModels {
	models := mediaModels{
		visionURL: cfg.VisionModelURL, visionKey: cfg.VisionModelKey, visionName: cfg.VisionModelName,
		audioURL: cfg.AudioModelURL, audioKey: cfg.AudioModelKey, audioName: cfg.AudioModelName,
	}
	if !isDeepSeekChat(cfg.TextModelURL) {
		return models
	}
	if models.visionURL == "" && models.visionKey == "" && models.visionName == "" {
		// deepseek-flash accepts image blocks on the same /chat/completions endpoint.
		models.visionURL, models.visionKey, models.visionName = cfg.TextModelURL, cfg.TextModelKey, cfg.TextModelName
	}
	if strings.TrimSpace(models.audioKey) == "" {
		// Speech recognition is a separate tool endpoint sharing the text key.
		models.audioURL = "https://api.deepseek.com/v1/tools/asr"
		models.audioKey = cfg.TextModelKey
		models.audioName = "deepseek-asr"
	}
	return models
}

func isDeepSeekChat(endpoint string) bool {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	return err == nil && strings.EqualFold(parsed.Hostname(), "api.deepseek.com")
}

func loadDotEnv() error {
	err := godotenv.Load()
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}

	err = godotenv.Load("backend/.env")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
