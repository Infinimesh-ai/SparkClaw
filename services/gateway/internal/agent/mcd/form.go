package mcd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

const McdCancelOption = "__cancel_order__"
const McdOtherStoreOption = "__search_stores__"

func McdSelect(name, label string, rows []map[string]any, key string) app.ApprovalInputField {
	field := app.ApprovalInputField{Name: name, Label: label, Type: app.ApprovalInputSelect, Required: true}
	for _, row := range rows {
		value := McdText(row[key])
		if value != "" {
			field.Options = append(field.Options, app.ApprovalInputOption{Value: value, Label: McdText(row["label"])})
		}
	}
	field.Options = append(field.Options, app.ApprovalInputOption{Value: McdCancelOption, Label: "都不符合，取消点餐"})
	return field
}

// mcdChoice is a question between fixed answers, each with its own label,
// instead of a list of official candidates.
func mcdChoice(name, label string, options ...app.ApprovalInputOption) app.ApprovalInputField {
	return app.ApprovalInputField{Name: name, Label: label, Type: app.ApprovalInputSelect, Required: true,
		Options: append(options, app.ApprovalInputOption{Value: McdCancelOption, Label: "取消点餐"})}
}
func McdEntry(id, label string, fields ...app.ApprovalInputField) app.ApprovalInputEntry {
	return app.ApprovalInputEntry{ID: id, Label: label, Summary: "", Fields: fields}
}
func McdCandidates(rows []map[string]any, key string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, r := range rows {
		if id := McdText(r[key]); id != "" {
			out[id] = r
		}
	}
	return out
}
func McdQuestionID(i int) string { return fmt.Sprintf("item_%d", i+1) }

func McdStateDigest(state *app.MCDOrderState) (string, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
