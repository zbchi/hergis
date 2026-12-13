package httpapi

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"shieldagent/backend/internal/cases"
)

func runKnowledgeTask(task agentTaskContext, hits []knowledgeHit, supplied bool) (analysisResponse, error) {
	answer := emptyTaskAnswer("knowledge_answer", "可先核实对方身份和要求；如涉及付款、验证码或共享屏幕，先停止相关操作，再通过自己查找的官方渠道处理。以下列出可核对的官方资料。")
	topic := sourceTopicForText(task.message.Content)
	switch topic {
	case "screen_sharing":
		answer.Reply = "共享屏幕可能暴露验证码和账户页面。若正在共享，先停止；共享期间不要操作银行或支付应用，并通过自己查找的官方渠道核实。"
	case "customer_service":
		answer.Reply = "遇到自称客服的退款要求，先通过自己查找的购物平台官方入口核实；不要按未经核实的要求付款或共享屏幕。"
	case "brush_order":
		answer.Reply = "刷单返利、先返小额再要求充值，是需要警惕的风险模式。不要为未核实的兼职要求垫资或充值。"
	case "gaming":
		answer.Reply = "游戏账号交易中，如果提现前被要求先交解冻费，应先暂停付款，并通过自己查找的官方渠道核实平台。"
	case "loan":
		answer.Reply = "网络贷款若在放款前要求先交解冻费，是高风险收费信号。先不要支付，通过自己查找的官方渠道核实。"
	case "acquaintance":
		answer.Reply = "自称老师、领导或熟人并要求转账时，应先暂停付款，通过自己查找的官方渠道核实身份和收费事项；如果掌握原有联系方式，也可直接确认。"
	case "investment":
		answer.Reply = "对声称稳赚不赔或掌握内幕消息的投资建议保持警惕；先通过自己查找的官方渠道核实，不向未核实的账户转账。"
	case "public_security":
		answer.Reply = "自称公检法要求把资金转入所谓“安全账户”，属于典型高风险话术。先不要转账，通过自己查找的官方渠道核实。"
	}
	var err error
	answer.Sources, err = officialSourceRefs(topic, 3)
	if err != nil {
		return analysisResponse{}, err
	}
	if len(answer.Sources) == 0 {
		answer.Reply = "目前没有匹配到对应主题的可信来源目录。请通过自己查找的官方渠道核实，不要仅凭此回复判断对象是否安全。"
	}
	if supplied {
		if document := relevantKnowledgeDocument(hits, topic); document != "" {
			answer.Reply = "知识库检索到相关主题《" + document + "》，仅作一般模式参考。" + answer.Reply
		} else {
			answer.Reply = "本次知识库没有检索到与问题主题匹配的资料。以下仅提供后端可信来源目录中的一般参考；请通过自己查找的官方渠道核实。"
		}
	}
	return answer, nil
}

func sourceTopicForText(text string) string {
	switch {
	case containsAny(text, "共享屏幕", "屏幕共享"):
		return "screen_sharing"
	case containsAny(text, "刷单", "返利"):
		return "brush_order"
	case containsAny(text, "游戏", "账号交易"):
		return "gaming"
	case containsAny(text, "贷款", "解冻费"):
		return "loan"
	case containsAny(text, "老师", "领导", "熟人", "同学", "亲友"):
		return "acquaintance"
	case containsAny(text, "投资", "理财", "稳赚", "高收益"):
		return "investment"
	case containsAny(text, "公检法", "安全账户", "警察", "公安"):
		return "public_security"
	case containsAny(text, "客服", "退款"):
		return "customer_service"
	default:
		return "general"
	}
}

func officialSourceRefs(topic string, limit int) ([]cases.OfficialSource, error) {
	var catalog []officialSource
	if err := json.Unmarshal(officialSourceJSON, &catalog); err != nil {
		return nil, err
	}
	refs := make([]cases.OfficialSource, 0, limit)
	for _, source := range catalog {
		if len(refs) == limit {
			break
		}
		for _, sourceTopic := range source.Topics {
			if sourceTopic == topic {
				refs = append(refs, cases.OfficialSource{SourceID: source.SourceID})
				break
			}
		}
	}
	return refs, nil
}

func runReportTask(task agentTaskContext) analysisResponse {
	answer := emptyTaskAnswer("case_report", "已按系统记录时间整理本案用户陈述与上传材料。报告不认定材料真伪或对方身份。")
	sections := &cases.ReportSections{
		Summary:  "本报告整理本案已保存的用户陈述与上传材料；解析文字仅供核对，不代表事实已获证实。",
		Timeline: []cases.ReportItem{}, Facts: []cases.ReportItem{},
		Uncertainties: []string{"用户陈述尚未经独立核验", "时间线按系统记录时间排列，不代表事件发生时间"},
		Actions:       []string{"通过自己查找的官方渠道核实相关事项"},
		Disclaimer:    "本报告仅供反诈线索整理，不能代替公安机关、银行或其他机构的正式认定。",
	}
	type event struct {
		at   int64
		item cases.ReportItem
	}
	events := make([]event, 0, len(task.messages)+len(task.evidence))
	statementCount := 0
	for _, message := range task.messages {
		if message.Role != "user" || message.ID == task.message.ID || isReportControlMessage(message.Content) {
			continue
		}
		statementCount++
		messageText := truncateRunes(message.Content, 200)
		if containsAny(messageText, "验证码", "密码", "身份证号", "银行卡号") {
			messageText = "此条陈述含可能的敏感账户信息，已省略原文，请在原消息中核对"
		} else {
			messageText = redactLongDigitRuns(messageText)
		}
		item := cases.ReportItem{
			Text:       "用户陈述：" + messageText,
			SourceRefs: []cases.SourceRef{{Type: "user_message", ID: message.ID}},
		}
		timelineItem := item
		timelineItem.Text = "系统记录于 " + reportRecordedAt(message.CreatedAt) + "；" + item.Text
		events = append(events, event{at: message.CreatedAt.UnixNano(), item: timelineItem})
		sections.Facts = append(sections.Facts, item)
	}
	items := sortedEvidence(task.evidence)
	for index, evidence := range items {
		ref := evidenceReference(evidence)
		materialDetail := ref.Observation
		if ref.Excerpt != nil {
			materialDetail += "；解析文字短摘录：“" + *ref.Excerpt + "”"
		}
		fileName := truncateRunes(strings.TrimSpace(evidence.FileName), 80)
		if containsAny(fileName, "验证码", "密码", "银行卡号", "身份证号") {
			fileName = "[文件名含敏感信息，已省略]"
		} else {
			fileName = redactLongDigitRuns(fileName)
		}
		item := cases.ReportItem{
			Text:       fmt.Sprintf("系统记录于 %s；用户上传材料 #%d（证据编号：%s，文件名：%s）；%s。材料内容与真实性待核实。", reportRecordedAt(evidence.CreatedAt), index+1, evidence.ID, fileName, materialDetail),
			SourceRefs: []cases.SourceRef{{Type: "evidence", ID: evidence.ID}},
		}
		events = append(events, event{at: evidence.CreatedAt.UnixNano(), item: item})
		if index < 100 {
			answer.EvidenceRefs = append(answer.EvidenceRefs, ref)
		}
	}
	if len(items) > 0 {
		sections.Uncertainties = append(sections.Uncertainties, "上传材料的解析内容及真实性尚待独立核实")
		sections.Actions = append(sections.Actions, "保留现有材料原文件")
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].at < events[j].at })
	for _, event := range events {
		sections.Timeline = append(sections.Timeline, event.item)
	}
	if len(items) > 100 {
		sections.Uncertainties = append(sections.Uncertainties, "证据引用列表只包含按上传时间排列的前100份材料")
	}
	if statementCount == 0 && len(items) == 0 {
		sections.Summary = "本案暂无可供整理的用户陈述或上传材料。"
	} else {
		sections.Summary = fmt.Sprintf("本报告整理本案已保存的%d条用户陈述、%d份上传材料；解析文字仅供核对，不代表事实已获证实。", statementCount, len(items))
	}
	answer.ReportSections = sections
	return answer
}

func reportRecordedAt(at time.Time) string {
	return at.UTC().Format("2006-01-02 15:04:05 UTC")
}

func isReportControlMessage(content string) bool {
	content = strings.TrimSpace(content)
	if len([]rune(content)) > 100 || containsAny(content, "有人", "对方", "我已", "我还没", "我被", "让我") {
		return false
	}
	return strings.HasPrefix(content, "整理证据") || strings.HasPrefix(content, "请整理") ||
		strings.HasPrefix(content, "给我整理") || strings.HasPrefix(content, "生成报告") ||
		strings.HasPrefix(content, "请生成") || strings.HasPrefix(content, "再生成") ||
		(strings.HasPrefix(content, "请根据本案") && strings.Contains(content, "生成"))
}
