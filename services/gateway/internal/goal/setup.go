package goal

import (
	"regexp"
	"strings"
)

// ---------- setup answers ----------

// SurveyAnswer is one answer of the setup questionnaire as the phone sends
// it: a quoted line "> 问题：答案".
type SurveyAnswer struct {
	Question string
	Answer   string
}

// ParseSurveyAnswers reads the quoted "> question：answer" lines of an
// owner message.
func ParseSurveyAnswers(text string) []SurveyAnswer {
	out := []SurveyAnswer{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, ">"):
			line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
		case strings.HasPrefix(line, "＞"):
			line = strings.TrimSpace(strings.TrimPrefix(line, "＞"))
		default:
			continue
		}
		q, a, ok := splitAnswer(line)
		if !ok {
			continue
		}
		out = append(out, SurveyAnswer{Question: q, Answer: a})
	}
	return out
}

func splitAnswer(line string) (string, string, bool) {
	i, n := strings.Index(line, "："), len("：")
	if j := strings.Index(line, ": "); j >= 0 && (i < 0 || j < i) {
		i, n = j, len(": ")
	}
	if i <= 0 {
		return "", "", false
	}
	q, a := strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+n:])
	return q, a, q != "" && a != ""
}

// AnswerValues splits a multiple-choice answer into its values; an "其他"
// choice keeps only the owner's own words.
func AnswerValues(answer string) []string {
	out := []string{}
	for _, v := range strings.FieldsFunc(answer, func(r rune) bool {
		// Not '，': an option label may hold one.
		return r == '、' || r == ',' || r == '；' || r == ';' || r == '\n'
	}) {
		v = strings.TrimSpace(v)
		for _, p := range []string{"其他：", "其他:", "其它：", "其它:", "其他-", "Other:", "other:"} {
			v = strings.TrimSpace(strings.TrimPrefix(v, p))
		}
		switch strings.ToLower(v) {
		case "", "其他", "其它", "other", "无", "none", "没有":
			continue
		}
		out = append(out, v)
	}
	return out
}

// Setup topics a questionnaire answer can be about (design 4.6).
const (
	TopicWatch      = "watch"
	TopicDone       = "done"
	TopicBoundaries = "boundaries"
	TopicCadence    = "cadence"
	TopicReport     = "report"
)

// AnswerTopic tells which setup topic a questionnaire question asks
// about, from its wording; "" when it is about something else.
func AnswerTopic(question string) string {
	q := strings.ToLower(question)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(q, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("汇报", "报告", "详细", "report", "detail"):
		return TopicReport
	case has("不该", "不要做", "不会做", "不能做", "边界", "限制", "should not", "not do", "boundar", "limit"):
		return TopicBoundaries
	case has("完成", "结束", "终点", "达成", "算成功", "done", "finish", "end"):
		return TopicDone
	case has("多久", "频率", "节奏", "什么时候提醒", "how often", "cadence", "rhythm"):
		return TopicCadence
	case has("关注", "盯", "跟踪", "追踪", "方面", "内容", "范围", "哪些", "watch", "track", "follow", "focus", "scope", "which"):
		return TopicWatch
	}
	return ""
}

// ChoseOngoing reports an answer that says the goal has no end.
func ChoseOngoing(answer string) bool {
	a := strings.ToLower(answer)
	for _, w := range []string{"持续关注", "没有终点", "不设终点", "长期", "一直", "ongoing", "no end"} {
		if strings.Contains(a, w) {
			return true
		}
	}
	return false
}

// OngoingDone is the done criteria of a goal the owner follows with no
// end.
func OngoingDone(zh bool) string { return pick(zh, "持续关注，没有终点", "Ongoing, no end") }

// IsOngoingDone reports the done criteria of a goal with no end.
func IsOngoingDone(done string) bool {
	done = strings.TrimSpace(done)
	return done == OngoingDone(true) || done == OngoingDone(false)
}

// ---------- targets ----------

// targetNumber is a number to reach: a verb of change or reaching, then a
// number with a unit ("减重5公斤", "攒到10万元", "lose 5 kg"). A bare
// number is not a target: "跌超过2%提醒我" is a focus condition.
var targetNumber = regexp.MustCompile(`(?i)(减|瘦|增重|增肌|增加|达到|攒|存|读|跑|写|背|练|提高到|降到|降低到|涨到|lose|gain|reach|save|read|run|write)[^，。；,;]{0,6}?([0-9]+(?:\.[0-9]+)?|[一二三四五六七八九十两百千万]+)\s*(公斤|千克|斤|kg|磅|lbs?|万元|美元|元|块|万|公里|千米|km|米|本|篇|页|名|小时|分钟|books?|pages?|miles?)`)

// TargetClause is the clause of the brief that names a number to reach
// (such as "三个月减重5公斤"), or "".
func TargetClause(brief string) string {
	for _, clause := range strings.FieldsFunc(brief, func(r rune) bool {
		return r == '，' || r == '。' || r == '；' || r == ';' || r == '\n' || r == '！' || r == '!' || r == '？' || r == '?'
	}) {
		clause = strings.TrimSpace(strings.Trim(clause, ",. "))
		if targetNumber.MatchString(clause) {
			return Truncate(clause, 80)
		}
	}
	return ""
}

// TargetDone is the done criteria of a goal whose brief names a number to
// reach, or "".
func TargetDone(brief string, zh bool) string {
	clause := TargetClause(brief)
	if clause == "" {
		return ""
	}
	return Truncate(pick(zh, "达成「"+clause+"」", "Reached: "+clause), MaxDoneCriteria)
}

// OwnDataTopic reports a topic only the owner can report (their body, their
// own activity), which becomes a user watch item.
func OwnDataTopic(topic string) bool {
	t := strings.ToLower(topic)
	for _, w := range []string{"体重", "身高", "体脂", "腰围", "饮食", "睡眠", "步数", "运动量", "心率", "血压", "血糖", "我的", "自己",
		"weight", "height", "body fat", "waist", "my ", "steps", "sleep", "diet"} {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}
