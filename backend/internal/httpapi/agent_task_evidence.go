package httpapi

import (
	"fmt"
	"sort"
	"strings"

	"shieldagent/backend/internal/cases"
)

func runEmergencyTask(task agentTaskContext) analysisResponse {
	query := task.message.Content
	answer := emptyTaskAnswer("emergency_guidance", "当前有需要先处理的账户或设备安全风险，请先停止相关操作，再通过自己查找的官方渠道核实。")
	level := "emergency"
	answer.RiskLevel = &level
	answer.ConfirmedFacts = quoteUserFacts(query)
	answer.TransferStatus = detectTransferStatus(query)
	answer.EvidenceRefs = evidenceRefsForIDs(task.evidence, task.message.EvidenceIDs)
	screen := containsAny(query, "已经打开屏幕共享", "已开启屏幕共享", "正在共享屏幕")
	paid := answer.TransferStatus == "paid"
	code := containsAny(query, "提供了验证码", "告诉了验证码", "泄露了验证码")
	installed := containsAny(query, "安装了可疑", "安装了对方")
	switch {
	case screen:
		answer.Reply = "你说已打开屏幕共享，请立即停止共享；若仍在共享，不要操作银行或支付应用。对方身份目前无法确认，后续需核实是否有账户异常。"
		answer.RiskSignals = append(answer.RiskSignals, "用户已打开屏幕共享，屏幕内容可能被他人看到")
		answer.Actions = append(answer.Actions, "立即停止屏幕共享", "若仍在共享，不要操作银行或支付应用")
		answer.MissingInformation = append(answer.MissingInformation, "屏幕共享是否仍在进行")
	case paid:
		answer.Reply = "你表示已付款。请不要按对方要求再付款，尽快通过自己查找的银行或支付平台官方渠道处理，并视情况联系公安机关。"
		answer.RiskSignals = append(answer.RiskSignals, "用户表示已发生付款")
		answer.Actions = append(answer.Actions, "停止按对方要求付款", "通过自己查找的银行或支付平台官方渠道处理，并视情况联系公安机关")
		answer.MissingInformation = append(answer.MissingInformation, "付款渠道")
		answer.NextQuestions = append(answer.NextQuestions, "这笔钱通过什么渠道转出？")
	case code:
		answer.Reply = "你说已提供验证码，请停止按对方要求操作，并通过自己查找的相关平台官方渠道保护账户。"
		answer.RiskSignals = append(answer.RiskSignals, "用户表示已提供验证码")
		answer.Actions = append(answer.Actions, "停止按对方要求操作", "通过自己查找的相关平台官方渠道保护账户")
		answer.MissingInformation = append(answer.MissingInformation, "验证码用于哪个账户")
		answer.NextQuestions = append(answer.NextQuestions, "该验证码用于哪个账户？")
	case installed:
		answer.Reply = "你说已安装对方要求的软件，请停止使用相关软件；在保障设备安全的前提下保存必要证据，再考虑卸载或寻求专业协助。"
		answer.RiskSignals = append(answer.RiskSignals, "用户表示已安装对方要求的软件")
		answer.Actions = append(answer.Actions, "停止使用相关软件", "在保障设备安全的前提下保存必要证据，再考虑卸载或寻求专业协助")
		answer.MissingInformation = append(answer.MissingInformation, "是否开启远程控制")
		answer.NextQuestions = append(answer.NextQuestions, "你是否开启了远程控制？")
	default:
		// Controller routing is untrusted. A mistaken emergency route must not
		// manufacture an emergency event or emergency risk rating.
		answer.ResponseType = "risk_assessment"
		answer.RiskLevel = nil
		answer.Reply = "目前无法仅凭这句话确认紧急事件。请先不要按未核实的要求付款，并补充对方具体要求。"
		answer.Actions = append(answer.Actions, "如对方要求付款，先不要支付")
	}
	if screen && paid {
		answer.Actions = append(answer.Actions, "如果已付款，请通过自己查找的银行或支付平台官方渠道处理")
	}
	if screen && code {
		answer.Actions = append(answer.Actions, "如果已提供验证码，请通过自己查找的相关平台官方渠道保护账户")
	}
	topic := sourceTopicForText(query)
	if paid && topic == "general" {
		topic = "payment"
	}
	answer.Sources, _ = officialSourceRefs(topic, 3)
	includeFollowup(&answer)
	return answer
}

func evidenceReference(item cases.Evidence) cases.EvidenceRef {
	observation := "已保存材料，解析文字仍需核实"
	var excerpt *string
	if item.ParseStatus == "failed" || strings.TrimSpace(item.ParsedText) == "" {
		observation = "该材料已保存，但未能提取可整理的文字"
	} else if containsAny(item.ParsedText, "验证码", "密码", "银行卡号", "支付密码") {
		observation = "材料解析文字包含敏感信息，展示时已省略；请核对原文件"
	} else if redactLongDigitRuns(item.ParsedText) != item.ParsedText {
		observation = "材料解析文字包含可能的敏感数字，展示时已省略；请核对原文件"
	} else if containsAny(item.ParsedText, "付款", "支付", "转账", "充值") {
		observation = "材料解析文字包含付款相关表述，具体内容和真实性请核对原文件"
	} else if containsAny(item.ParsedText, "http://", "https://", "网址", "链接") {
		observation = "材料解析文字包含网址相关表述，具体内容和真实性请核对原文件"
	} else {
		observation = "材料已提取可读文字，具体内容和真实性请核对原文件"
	}
	if item.ParseStatus == "parsed" && !containsAny(item.ParsedText, "验证码", "密码", "银行卡号", "支付密码") && redactLongDigitRuns(item.ParsedText) == item.ParsedText {
		short := truncateRunes(item.ParsedText, 60)
		if short != "" {
			excerpt = &short
		}
	}
	return cases.EvidenceRef{EvidenceID: item.ID, Observation: observation, Excerpt: excerpt}
}

func sortedEvidence(items []cases.Evidence) []cases.Evidence {
	copyItems := append([]cases.Evidence(nil), items...)
	sort.SliceStable(copyItems, func(i, j int) bool { return copyItems[i].CreatedAt.Before(copyItems[j].CreatedAt) })
	return copyItems
}

func runEvidenceTask(task agentTaskContext) analysisResponse {
	answer := emptyTaskAnswer("evidence_summary", "已按上传时间整理本案已保存的材料。材料解析文字只是待核实线索，不能单凭它认定对方身份或付款事实。")
	items := sortedEvidence(task.evidence)
	if len(items) == 0 {
		answer.Reply = "本案目前没有已保存的证据材料。你可以先上传材料，再让我整理。"
		return answer
	}
	limit := len(items)
	if limit > 100 {
		limit = 100
		answer.Reply = fmt.Sprintf("本案有%d份材料，本次按上传时间整理前100份。材料解析文字只作为待核实线索。", len(items))
	}
	for _, item := range items[:limit] {
		answer.EvidenceRefs = append(answer.EvidenceRefs, evidenceReference(item))
	}
	answer.Actions = append(answer.Actions, "点击证据编号核对对应原文件")
	return answer
}
