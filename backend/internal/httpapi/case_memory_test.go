package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"shieldagent/backend/internal/casememory"
	"shieldagent/backend/internal/cases"
)

func longMemoryConversation(turns int) []cases.Message {
	when := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)
	messages := []cases.Message{{ID: "opening", CaseID: "case-a", Role: "user", Content: "有人找我做兼职，要求先支付500元押金，这笔我还没付。我在西安上学。", CreatedAt: when}}
	for index := 0; index < turns; index++ {
		messages = append(messages,
			cases.Message{ID: fmt.Sprintf("assistant-%d", index), CaseID: "case-a", Role: "assistant", Content: "助手假设用户安装了隐秘软件，但用户并未确认。", CreatedAt: when.Add(time.Duration(2*index+1) * time.Second)},
			cases.Message{ID: fmt.Sprintf("user-%d", index), CaseID: "case-a", Role: "user", Content: fmt.Sprintf("今天读完了第%d页公开资料。", index), CreatedAt: when.Add(time.Duration(2*index+2) * time.Second)},
		)
	}
	return messages
}

func TestCaseMemoryKeepsOpeningAfterHundredsOfTurns(t *testing.T) {
	messages := longMemoryConversation(350)
	state := casememory.State{Schema: casememory.Schema, CaseID: "case-a"}
	// Exercise incremental compaction, as well as the one-shot history backfill.
	for end := 1; end <= len(messages); end += 2 {
		state = advanceCaseMemory(state, "case-a", messages[:end])
	}
	encoded, _ := json.Marshal(state)
	var restarted casememory.State
	if err := json.Unmarshal(encoded, &restarted); err != nil {
		t.Fatal(err)
	}
	current := cases.Message{ID: "current", Role: "user", Content: "还记得最开始那笔押金和我在哪里上学吗？"}
	messages = append(messages, current)
	recalled := recallCaseMemory(restarted.Facts, messages, current)
	text, _ := json.Marshal(recalled)
	if !strings.Contains(string(text), "500元押金") || !strings.Contains(string(text), "西安上学") || !strings.Contains(string(text), `"message_id":"opening"`) {
		t.Fatalf("opening facts were lost after 350 turns: %s", text)
	}
	if strings.Contains(string(text), "隐秘软件") || len(restarted.Facts) > maxStoredMemoryFacts || len(recalled) > maxRecalledFacts {
		t.Fatal("assistant assumptions entered memory or memory became unbounded")
	}
	characters := 0
	for _, fact := range recalled {
		characters += utf8.RuneCountInString(fact.Quote)
	}
	if characters > memoryRuneBudget {
		t.Fatalf("memory exceeded the model input budget: %d", characters)
	}
}

func TestCaseMemoryPreservesCorrectionAndRejectsForeignFacts(t *testing.T) {
	messages := longMemoryConversation(30)
	correction := cases.Message{ID: "correction", Role: "user", Content: "更正一下，最初那笔押金实际是800元，这笔仍未支付。", CreatedAt: messages[len(messages)-1].CreatedAt.Add(time.Second)}
	messages = append(messages, correction)
	for index := 0; index < 30; index++ {
		messages = append(messages, cases.Message{ID: fmt.Sprintf("after-%d", index), Role: "user", Content: "今天看了一些公开资料。", CreatedAt: correction.CreatedAt.Add(time.Duration(index+1) * time.Second)})
	}
	state := advanceCaseMemory(casememory.State{}, "case-a", messages)
	state.Facts = append(state.Facts,
		casememory.Fact{MessageID: "other-case", Quote: "别的案件的保密内容"},
		casememory.Fact{MessageID: "assistant-1", Quote: "助手假设用户安装了隐秘软件，但用户并未确认。"},
		casememory.Fact{MessageID: "opening", Quote: "伪造的用户陈述"},
	)
	state = advanceCaseMemory(state, "case-a", messages)
	current := cases.Message{ID: "current", Role: "user", Content: "那笔押金到底是多少？"}
	recalled := recallCaseMemory(state.Facts, append(messages, current), current)
	text, _ := json.Marshal(recalled)
	old, updated := strings.Index(string(text), "500元"), strings.Index(string(text), "800元")
	if old < 0 || updated <= old || strings.Contains(string(text), "保密内容") || strings.Contains(string(text), "伪造") || strings.Contains(string(text), "隐秘软件") {
		t.Fatalf("correction order or source validation failed: %s", text)
	}
}

type memoryPromptModel struct {
	input  string
	answer string
}

func (m *memoryPromptModel) Configured() bool { return true }
func (m *memoryPromptModel) Complete(_ context.Context, _, input string) (string, error) {
	m.input = input
	return m.answer, nil
}

func TestLongMemoryReachesModelAndFactGuardDuringOutage(t *testing.T) {
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer unavailable.Close()
	model := &memoryPromptModel{answer: `{"reply":"你之前提到已安装软件，先不要按未核实的要求操作。","risk_level":"high","next_questions":[],"actions":[]}`}
	s, store := localTestServer(t, model)
	item, err := store.CreateCase("memory test", "")
	if err != nil {
		t.Fatal(err)
	}
	s.SetCaseMemory(casememory.NewClient(unavailable.URL, ""))
	messages := longMemoryConversation(40)
	messages[0].Content += "我已安装了对方要求的软件。"
	current := cases.Message{ID: "current", Role: "user", Content: "接下来该怎么处理这件事？"}
	answer, err := s.runRiskTask(context.Background(), agentTaskContext{caseID: item.ID, message: current, messages: append(messages, current)})
	if err != nil || !strings.Contains(answer.Reply, "已安装软件") || !strings.Contains(model.input, "500元押金") || !strings.Contains(model.input, "本案长期记忆") {
		t.Fatalf("memory did not survive the model/validation path: %#v err=%v", answer, err)
	}
	model.answer = `{"reply":"你已支付这笔费用，请保留转账记录。","risk_level":"high","next_questions":[],"actions":[]}`
	current = cases.Message{ID: "current-correction", Role: "user", Content: "更正一下，那笔500元押金我还没付。"}
	answer, err = s.runRiskTask(context.Background(), agentTaskContext{caseID: item.ID, message: current, messages: append(messages, current)})
	if err != nil || strings.Contains(answer.Reply, "已支付") || !strings.Contains(answer.Reply, "尚未支付") {
		t.Fatalf("old memory overrode the current correction: %#v err=%v", answer, err)
	}
}

func TestMemorySkipsSensitiveAndHypotheticalTextWithoutLosingLongMessageTail(t *testing.T) {
	for _, text := range []string{"我的密码是private-credential", "验证码是abcde", "如果有人要求我付500元怎么办？", "对方有没有要求安装软件？"} {
		if quotes := memoryQuotes(text); len(quotes) != 0 {
			t.Fatalf("sensitive or hypothetical text became memory: %q", text)
		}
	}
	text := strings.Repeat("这是我当时观察到的情况", 140) + "对方要求支付800元保证金"
	quotes := memoryQuotes(text)
	if !strings.Contains(strings.Join(quotes, ""), "800元保证金") {
		t.Fatal("a late detail in the opening message was truncated")
	}
	if got := redactMemoryNumbers("金额200000元，联系号码13812345678"); got != "金额200000元，联系号码[已隐去数字]" {
		t.Fatalf("amount or contact redaction was incorrect: %s", got)
	}
}

func TestShortMemoryAnswersKeepQuestionWithoutPromotingAssistantAssumptions(t *testing.T) {
	messages := longMemoryConversation(0)
	messages = append(messages,
		cases.Message{ID: "city-question", Role: "assistant", Content: "你在哪个城市上学？"},
		cases.Message{ID: "city", Role: "user", Content: "成都"},
		cases.Message{ID: "payment-question", Role: "assistant", Content: "这笔钱已经付了吗？"},
		cases.Message{ID: "payment", Role: "user", Content: "还没"},
	)
	for index := 0; index < 30; index++ {
		messages = append(messages, cases.Message{ID: fmt.Sprintf("filler-%d", index), Role: "user", Content: "谢谢"})
	}
	state := advanceCaseMemory(casememory.State{}, "case-a", messages)
	current := cases.Message{ID: "now", Role: "user", Content: "我在哪里上学，那笔钱付了吗？"}
	recalled := recallCaseMemory(state.Facts, append(messages, current), current)
	var city, payment bool
	for _, fact := range recalled {
		city = city || (fact.Quote == "成都" && fact.Question == "你在哪个城市上学？")
		payment = payment || (fact.Quote == "还没" && fact.Question == "这笔钱已经付了吗？")
	}
	if !city || !payment {
		t.Fatal("short answers lost their original question after 30 turns")
	}
}
