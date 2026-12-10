package goals

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

func GoalZH(doc goal.Doc, text string) bool {
	if doc.Goal.Language != "" {
		return doc.Goal.Language == "zh"
	}
	return textlang.IsChinese(text)
}

// MatchGoal picks the goal a sentence names: the goal whose title or
// category words it mentions best. Several equally good matches, or no
// match among several goals, are ambiguous.
func MatchGoal(candidates []goal.Doc, text, ref string) (*goal.Doc, []goal.Doc) {
	text = strings.ToLower(text + " " + ref)
	best, bestScore := -1, 0
	tie := false
	for i, d := range candidates {
		score := goalMatchScore(d.Goal, text)
		switch {
		case score > bestScore:
			best, bestScore, tie = i, score, false
		case score == bestScore && score > 0:
			tie = true
		}
	}
	if best >= 0 && !tie {
		return &candidates[best], nil
	}
	if len(candidates) == 1 {
		return &candidates[0], nil
	}
	return nil, candidates
}

var goalCategoryWords = map[string][]string{
	goal.CategoryFinance: {"股票", "股市", "大盘", "a股", "基金", "理财", "存钱", "黄金", "stock", "fund", "saving", "gold"},
	goal.CategoryNews:    {"新闻", "资讯", "要闻", "news"},
	goal.CategorySport:   {"跑步", "运动", "健身", "跑", "球", "run", "sport", "workout"},
	goal.CategoryHealth:  {"减重", "减肥", "体重", "喝水", "睡眠", "健康", "weight", "health", "sleep"},
	goal.CategoryStudy:   {"学习", "单词", "论文", "考试", "study", "word", "paper"},
	goal.CategoryLife:    {"门票", "习惯", "生活", "ticket", "habit"},
}

func goalMatchScore(g goal.Goal, text string) int {
	score := 0
	title := strings.ToLower(g.Title)
	if title != "" && strings.Contains(text, title) {
		score += 10
	}
	runes := []rune(title)
	for i := 0; i+1 < len(runes); i++ {
		if pair := string(runes[i : i+2]); strings.TrimSpace(pair) == pair && strings.Contains(text, pair) {
			score++
		}
	}
	for _, word := range strings.Fields(title) {
		if len(word) > 3 && strings.Contains(text, word) {
			score += 2
		}
	}
	for _, word := range goalCategoryWords[g.Category] {
		if strings.Contains(text, word) {
			score += 2
			break
		}
	}
	return score
}

// GuessGoalCategory reads the category of a main-chat creation request;
// setup refines everything else. Version 4 goals have no kind.
func GuessGoalCategory(text string) string {
	lower := strings.ToLower(text)
	for _, c := range []string{goal.CategoryFinance, goal.CategoryNews, goal.CategoryHealth, goal.CategorySport, goal.CategoryStudy, goal.CategoryLife} {
		for _, word := range goalCategoryWords[c] {
			if strings.Contains(lower, word) {
				return c
			}
		}
	}
	return goal.CategoryOther
}

// WriteGoalFiles writes a record's 产出物 under the owner's workspace. Paths
// come from goal.ApplyUpdate (goals/<goal_id>/<record>-<n>.<ext>).
func WriteGoalFiles(workspace string, files []goal.FileWrite) error {
	for _, f := range files {
		rel := filepath.Clean(filepath.FromSlash(f.Path))
		if filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
			return goal.ErrInvalid
		}
		path := filepath.Join(workspace, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("goal object folder: %w", err)
		}
		if err := os.WriteFile(path, f.Content, 0o600); err != nil {
			return fmt.Errorf("goal object: %w", err)
		}
	}
	return nil
}

// confirmPrompt matches a line that asks the owner to tap 开始跟进 / Start.
var confirmPrompt = regexp.MustCompile(`(?i)((tap|click|press|reply|say)\b.{0,20}开始跟进|(点击|点按|轻点|点|回复|发送).{0,6}[“"「『]?开始跟进|开始跟进\s*/\s*start)`)

// StripConfirmPrompt drops the lines of a reply that ask to confirm the
// setup; the rest is kept as written.
func StripConfirmPrompt(text string) string {
	if !confirmPrompt.MatchString(text) {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !confirmPrompt.MatchString(line) {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// SameRecordText reports whether two record summaries say the same thing,
// ignoring case, spacing and punctuation.
func SameRecordText(a, b string) bool {
	norm := func(s string) string {
		var out strings.Builder
		for _, r := range strings.ToLower(s) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out.WriteRune(r)
			}
		}
		return out.String()
	}
	na := norm(a)
	return na != "" && na == norm(b)
}

// RetryIncompleteOutput makes one more call when the model ran on to its
// output budget (finish_reason=length). That happens now and then on an
// ordinary goal request (about 1 in 30 on the product model, after ~73 s);
// the same request almost always succeeds on the second try.
func RetryIncompleteOutput(ctx context.Context, call func() (modelrouter.ChatResult, error)) (modelrouter.ChatResult, error) {
	response, err := call()
	var incomplete *modelrouter.IncompleteOutputError
	// Whitespace runaway was already retried once by the model router.
	if err != nil && errors.As(err, &incomplete) && incomplete.FinishReason != modelrouter.FinishWhitespaceRunaway && ctx.Err() == nil {
		response, err = call()
	}
	return response, err
}

// RecordKey is what two checks are compared by: the summary, or when there
// is none, the headline and the figures.
func RecordKey(summary, headline string, metrics []goal.Metric) string {
	if strings.TrimSpace(summary) != "" {
		return summary
	}
	key := headline
	for _, m := range metrics {
		key += "|" + m.Label + "=" + m.Value
	}
	return key
}

// GoalTitleForModel hides the placeholder title (the request cut short) so the
// setup model writes a real one instead of keeping it.
func GoalTitleForModel(g goal.Goal) string {
	if g.State == goal.StateSettingUp && goal.CutTitle(g.Title) {
		return ""
	}
	return g.Title
}
