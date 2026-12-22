package httpapi

import (
	"context"
	"log"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"shieldagent/backend/internal/casememory"
	"shieldagent/backend/internal/cases"
)

const (
	maxStoredMemoryFacts = 256
	maxRecalledFacts     = 24
	memoryRuneBudget     = 4000
)

func (s *Server) SetCaseMemory(client *casememory.Client) { s.caseMemory = client }

func (s *Server) lockCaseConversation(caseID string) func() {
	var bucket uint32
	for _, char := range caseID {
		bucket = bucket*31 + uint32(char)
	}
	lock := &s.caseTurns[bucket%uint32(len(s.caseTurns))]
	lock.Lock()
	return lock.Unlock
}

// prepareCaseMemory runs only for case-bound consultations. Emergency responses
// stay immediate; their saved user statements are picked up on the next normal
// turn. It checkpoints user statements, never assistant guesses or public texts.
func (s *Server) prepareCaseMemory(ctx context.Context, task agentTaskContext) []casememory.Fact {
	if task.caseID == "" || !s.caseMemory.Enabled() {
		return nil
	}
	update := func(state casememory.State) casememory.State {
		return advanceCaseMemory(state, task.caseID, task.messages)
	}
	state, err := s.caseMemory.Update(ctx, task.caseID, update)
	if err != nil {
		// The original case messages are already durable. Rebuild the same
		// bounded projection without preventing a reply; retry persistence on
		// the next consultation. Do not log private messages or upstream bodies.
		log.Printf("case memory unavailable; rebuilding from saved messages: %v", err)
		state = update(casememory.State{Schema: casememory.Schema, CaseID: task.caseID})
	}
	return recallCaseMemory(state.Facts, task.messages, task.message)
}

// memoryQuotes is extractive: stored text must be reproducible from a specific
// user message. Credentials and long contact numbers are excluded. Hypothetical
// examples and questions do not become case facts.
func memoryQuotes(text string) []string {
	var result []string
	var clauses []string
	start := 0
	for index, char := range text {
		if strings.ContainsRune("。；;！？!?\r\n", char) {
			end := index + utf8.RuneLen(char)
			clauses = append(clauses, text[start:end])
			start = end
		}
	}
	clauses = append(clauses, text[start:])
	for _, quote := range clauses {
		quote = strings.TrimSpace(quote)
		if quote == "" || isQuestionClause(quote) || containsAny(quote,
			"密码", "口令", "验证码", "银行卡号", "身份证号", "私钥", "api_key", "API_KEY", "token=", "Bearer ",
			"如果", "假设", "例如", "比如", "举个例子") {
			continue
		}
		// Split rather than truncate: an important detail near the end of a
		// long opening message remains eligible for later retrieval.
		runes := []rune(redactMemoryNumbers(quote))
		for len(runes) > 0 {
			length := min(200, len(runes))
			result = append(result, string(runes[:length]))
			runes = runes[length:]
		}
	}
	return result
}

// Explicit amounts remain useful case facts. Other long digit sequences can be
// account or contact numbers and follow the existing redaction policy.
func redactMemoryNumbers(text string) string {
	runes := []rune(text)
	var output strings.Builder
	for index := 0; index < len(runes); {
		end := index
		for end < len(runes) && unicode.IsDigit(runes[end]) {
			end++
		}
		if end == index {
			output.WriteRune(runes[index])
			index++
			continue
		}
		suffix := strings.TrimLeft(string(runes[end:]), " ")
		amount := strings.HasPrefix(suffix, "元") || strings.HasPrefix(suffix, "块") || (index > 0 && strings.ContainsRune("¥￥", runes[index-1]))
		if end-index >= 6 && !amount {
			output.WriteString("[已隐去数字]")
		} else {
			output.WriteString(string(runes[index:end]))
		}
		index = end
	}
	return output.String()
}

// Short replies need the preceding question to retain their meaning. This
// field remains assistant context, never a confirmed user statement, and is
// reconstructed from the source message on every read rather than trusted.
func memoryQuestion(messages []cases.Message, position int, quote string) string {
	if utf8.RuneCountInString(quote) > 12 || position == 0 || messages[position-1].Role != "assistant" {
		return ""
	}
	question := messages[position-1].Content
	if !strings.ContainsAny(question, "？?") || containsAny(question, "密码", "验证码", "私钥", "api_key", "Bearer ") {
		return ""
	}
	runes := []rune(redactLongDigitRuns(question))
	if len(runes) > 120 {
		runes = runes[len(runes)-120:]
	}
	return string(runes)
}

func advanceCaseMemory(state casememory.State, caseID string, messages []cases.Message) casememory.State {
	state.Schema, state.CaseID = casememory.Schema, caseID
	start := 0
	if state.ThroughID != "" {
		found := false
		for index, message := range messages {
			if message.ID == state.ThroughID && message.Role == "user" {
				start, found = index+1, true
				break
			}
		}
		if !found {
			state.Facts, state.ThroughID = nil, ""
		}
	}
	// Revalidate source identity and exact extractive text on readback, including
	// after restart. A foreign or edited projection cannot supply case facts.
	valid := make(map[string]map[string]bool)
	positions := make(map[string]int)
	sourceTimes := make(map[string]cases.Message)
	for index, message := range messages {
		positions[message.ID] = index
		if message.Role == "user" {
			sourceTimes[message.ID] = message
			quotes := make(map[string]bool)
			for _, quote := range memoryQuotes(message.Content) {
				quotes[quote] = true
			}
			valid[message.ID] = quotes
		}
	}
	seen := make(map[string]bool)
	facts := make([]casememory.Fact, 0, len(state.Facts))
	for _, fact := range state.Facts {
		key := fact.MessageID + "\n" + fact.Quote
		if valid[fact.MessageID][fact.Quote] && !seen[key] {
			fact.At = sourceTimes[fact.MessageID].CreatedAt
			fact.Question = memoryQuestion(messages, positions[fact.MessageID], fact.Quote)
			facts = append(facts, fact)
			seen[key] = true
		}
	}
	for _, message := range messages[start:] {
		if message.Role != "user" {
			continue
		}
		for _, quote := range memoryQuotes(message.Content) {
			key := message.ID + "\n" + quote
			if !seen[key] {
				facts = append(facts, casememory.Fact{MessageID: message.ID, Quote: quote, Question: memoryQuestion(messages, positions[message.ID], quote), At: message.CreatedAt})
				seen[key] = true
			}
		}
		state.ThroughID = message.ID
	}
	if len(facts) > maxStoredMemoryFacts {
		// Keep the earliest statements as anchors. Retain subsequent facts by
		// domain relevance, with newer statements winning equal scores. Raw
		// history remains in cases.json even when a projection reaches its cap.
		tail := append([]casememory.Fact(nil), facts[16:]...)
		sort.SliceStable(tail, func(i, j int) bool {
			left, right := memoryImportance(tail[i].Quote), memoryImportance(tail[j].Quote)
			if left != right {
				return left > right
			}
			return positions[tail[i].MessageID] > positions[tail[j].MessageID]
		})
		facts = append(facts[:16:16], tail[:maxStoredMemoryFacts-16]...)
	}
	sort.SliceStable(facts, func(i, j int) bool { return positions[facts[i].MessageID] < positions[facts[j].MessageID] })
	state.Facts = facts
	return state
}

func memoryImportance(text string) int {
	score := 0
	for _, term := range []string{"转账", "付款", "支付", "充值", "返利", "押金", "保证金", "元", "兼职", "客服", "投资", "软件", "屏幕共享", "平台", "要求", "让我", "联系", "报警"} {
		if strings.Contains(text, term) {
			score += 3
		}
	}
	if containsAny(text, "更正", "纠正", "记错", "说错", "实际", "已经", "还没", "没有付", "尚未") {
		score += 12
	}
	return score
}

// recallCaseMemory bounds the model input, retaining opening statements and
// ranking additional old facts with Chinese bigrams and domain relevance. Every
// selected quote is then restored to original message order. Recent messages
// are supplied separately by runRiskTask and always take precedence.
func recallCaseMemory(facts []casememory.Fact, messages []cases.Message, current cases.Message) []casememory.Fact {
	positions := make(map[string]int)
	recent := make(map[string]bool)
	remaining := 10
	for index := len(messages) - 1; index >= 0; index-- {
		message := messages[index]
		positions[message.ID] = index
		if message.ID != current.ID && remaining > 0 && (message.Role == "user" || message.Role == "assistant") {
			recent[message.ID] = true
			remaining--
		}
	}
	var candidates []casememory.Fact
	for _, fact := range facts {
		if _, exists := positions[fact.MessageID]; exists && fact.MessageID != current.ID && !recent[fact.MessageID] {
			candidates = append(candidates, fact)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	terms := memoryTerms(current.Content)
	anchors := min(8, len(candidates))
	selected := append([]casememory.Fact(nil), candidates[:anchors]...)
	tail := append([]casememory.Fact(nil), candidates[anchors:]...)
	score := func(fact casememory.Fact) int {
		value := memoryImportance(fact.Quote)
		for term := range terms {
			if strings.Contains(strings.ToLower(fact.Quote), term) {
				value += 8
			}
		}
		return value
	}
	sort.SliceStable(tail, func(i, j int) bool {
		left, right := score(tail[i]), score(tail[j])
		if left != right {
			return left > right
		}
		return positions[tail[i].MessageID] > positions[tail[j].MessageID]
	})
	used := 0
	for _, fact := range selected {
		used += utf8.RuneCountInString(fact.Quote) + utf8.RuneCountInString(fact.Question)
	}
	for _, fact := range tail {
		if len(selected) >= maxRecalledFacts {
			break
		}
		length := utf8.RuneCountInString(fact.Quote) + utf8.RuneCountInString(fact.Question)
		if used+length <= memoryRuneBudget {
			selected = append(selected, fact)
			used += length
		}
	}
	sort.SliceStable(selected, func(i, j int) bool { return positions[selected[i].MessageID] < positions[selected[j].MessageID] })
	return selected
}

func memoryTerms(text string) map[string]bool {
	terms := make(map[string]bool)
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		runes := []rune(word)
		if len(runes) >= 2 {
			terms[word] = true
		}
		for index := 0; index+1 < len(runes); index++ {
			terms[string(runes[index:index+2])] = true
		}
	}
	return terms
}
