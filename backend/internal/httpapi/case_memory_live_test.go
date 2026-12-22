package httpapi

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/joho/godotenv"

	"shieldagent/backend/internal/casememory"
	"shieldagent/backend/internal/config"
	"shieldagent/backend/internal/textmodel"
)

// This opt-in acceptance test uses only synthetic case data and makes two real
// model calls. Run against a disposable PowerContext database, never production
// memory. Credentials are loaded inside the test and never printed or copied.
func TestLiveModelRemembersAndCorrectsAfterFortyTurns(t *testing.T) {
	if os.Getenv("HERGIS_TEST_LIVE_MODEL") != "1" {
		t.Skip("real model acceptance is opt-in")
	}
	if file := os.Getenv("HERGIS_TEST_MODEL_ENV"); file != "" {
		values, err := godotenv.Read(file)
		if err != nil {
			t.Fatal("cannot load the selected model environment")
		}
		for name, value := range values {
			if strings.HasPrefix(name, "SHIELDAGENT_TEXT_MODEL_") {
				t.Setenv(name, value)
			}
		}
	}
	cfg := config.Load()
	model := textmodel.NewClient(cfg.TextModelURL, cfg.TextModelKey, cfg.TextModelName, cfg.RequestTimeout)
	endpoint := os.Getenv("HERGIS_TEST_MEMORY_URL")
	if !model.Configured() || endpoint == "" {
		t.Fatal("model and disposable memory service must be configured explicitly")
	}
	s, store := localTestServer(t, model)
	s.SetCaseMemory(casememory.NewClient(endpoint, ""))
	item, err := store.CreateCase("synthetic memory acceptance", "")
	if err != nil {
		t.Fatal(err)
	}
	add := func(role, text string) {
		t.Helper()
		if _, err := store.AddMessage(item.ID, role, text); err != nil {
			t.Fatal(err)
		}
	}
	filler := func() {
		for index := 0; index < 40; index++ {
			add("assistant", "可以，我们按你描述的情况继续了解。")
			add("user", fmt.Sprintf("今天读完了第%d页公开资料。", index))
		}
	}
	add("user", "有人找我做兼职，要求先付500元押金，这笔还没付。我在西安上学。")
	filler()
	check := func(amount, city string) {
		t.Helper()
		message, err := store.AddMessage(item.ID, "user", "请复述我目前说过的那笔押金金额和我上学所在的城市。")
		if err != nil {
			t.Fatal(err)
		}
		answer, err := s.investigateLocal(context.Background(), item.ID, message)
		if err != nil {
			t.Fatalf("live memory consultation failed: %v", err)
		}
		if !strings.Contains(answer.Reply, amount) || !strings.Contains(answer.Reply, city) {
			t.Fatalf("model did not recall the current synthetic facts: %s", answer.Reply)
		}
	}
	check("500", "西安")
	add("user", "更正一下，刚核对最初那笔押金是800元，我在成都上学，前面两个信息说错了。这笔仍然没付。")
	filler()
	check("800", "成都")
}
