package cases

import (
	"strings"
	"unicode"
)

// Callers hold the store lock. Deriving legacy placeholder titles on reads
// keeps old records useful without rewriting their data or recency timestamps.
func (s *Store) withMessageTitleLocked(item Case) Case {
	if item.TitleEdited || !defaultCaseTitle(item.Title) {
		return item
	}
	for _, message := range s.data.Messages[item.ID] {
		if message.Role == "user" && strings.TrimSpace(message.Content) != "" {
			if title := messageTitle(message.Content); title != "" {
				item.Title = title
			}
			break
		}
	}
	return item
}

func defaultCaseTitle(title string) bool {
	return title == "" || title == "新的反诈调查" || title == "新建调查"
}

// Use the user's own words, keep Chinese characters intact, and omit long
// digit sequences so account numbers and phone numbers do not enter navigation.
func messageTitle(content string) string {
	content = strings.Join(strings.Fields(content), " ")
	content = strings.Map(func(char rune) rune {
		if unicode.IsControl(char) {
			return -1
		}
		return char
	}, content)
	runes := []rune(content)
	var title strings.Builder
	for i := 0; i < len(runes); {
		j := i
		for j < len(runes) && unicode.IsDigit(runes[j]) {
			j++
		}
		if j-i >= 6 {
			title.WriteString("[已隐去数字]")
			i = j
			continue
		}
		title.WriteRune(runes[i])
		i++
	}
	runes = []rune(strings.TrimSpace(title.String()))
	if len(runes) > 28 {
		return strings.TrimRight(string(runes[:28]), " ，,。；;：:！？!?") + "…"
	}
	return string(runes)
}
