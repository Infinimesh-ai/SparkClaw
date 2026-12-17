package goals

import (
	"context"
	"errors"
	"strings"

	agentgoals "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailmanagement"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/productsearch"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// MailStore is the synchronized mail a goal reads: the email management
// projection the 邮件 page shows.
type MailStore interface {
	Messages(ctx context.Context, q store.EmailQuery) (emailmanagement.MessagesView, error)
	Message(ctx context.Context, owner, id string) (emailmanagement.MessageView, error)
}

// ProductSearcher runs the JD and Taobao product search scripts
// (productsearch.Service).
type ProductSearcher interface {
	Search(ctx context.Context, platform string, q productsearch.Query) (productsearch.Result, error)
}

// WithMail lets goals read the owner's synchronized mail.
func (b *AgentBackend) WithMail(m MailStore) *AgentBackend {
	if m != nil {
		b.mail.Store(&m)
	}
	return b
}

// WithShopping lets goals look product prices up on JD and Taobao.
func (b *AgentBackend) WithShopping(p ProductSearcher) *AgentBackend {
	if p != nil {
		b.shops.Store(&p)
	}
	return b
}

func (b *AgentBackend) mailStore() MailStore {
	if p := b.mail.Load(); p != nil {
		return *p
	}
	return nil
}

func (b *AgentBackend) GoalMailReady() bool { return b.mailStore() != nil }

func (b *AgentBackend) SearchGoalMail(ctx context.Context, ownerID, keyword string, limit int) ([]agentgoals.GoalMail, error) {
	m := b.mailStore()
	if m == nil {
		return nil, errors.New("mail is not available")
	}
	view, err := m.Messages(ctx, store.EmailQuery{OwnerID: ownerID, Search: keyword, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := []agentgoals.GoalMail{}
	for _, v := range view.Messages {
		if verificationMail(v) {
			continue
		}
		out = append(out, agentgoals.GoalMail{ID: v.ID, From: v.From, Subject: v.Subject, ArrivedAt: v.ArrivedAt, Summary: v.Summary})
	}
	return out, nil
}

func (b *AgentBackend) ReadGoalMail(ctx context.Context, ownerID, id string) (agentgoals.GoalMail, error) {
	m := b.mailStore()
	if m == nil {
		return agentgoals.GoalMail{}, errors.New("mail is not available")
	}
	v, err := m.Message(ctx, ownerID, id)
	if err != nil {
		return agentgoals.GoalMail{}, err
	}
	if verificationMail(v) {
		return agentgoals.GoalMail{ID: v.ID, From: v.From, ArrivedAt: v.ArrivedAt}, nil
	}
	return agentgoals.GoalMail{ID: v.ID, From: v.From, Subject: v.Subject, ArrivedAt: v.ArrivedAt, Summary: v.Summary, Body: v.BodyText}, nil
}

// verificationMail is a mail carrying a sign-in code: a goal never reads it.
func verificationMail(v emailmanagement.MessageView) bool {
	return v.Verification != nil || (v.Classification != nil && strings.EqualFold(v.Classification.NotificationSubtype, "verification"))
}

func (b *AgentBackend) GoalShoppingReady() bool { return b.shops.Load() != nil }

func (b *AgentBackend) SearchGoalProduct(ctx context.Context, platform string, q goal.ProductQuery, limit int) (agentgoals.GoalProductResult, error) {
	p := b.shops.Load()
	if p == nil {
		return agentgoals.GoalProductResult{}, errors.New("product search is not available")
	}
	res, err := (*p).Search(ctx, platform, productsearch.Query{Name: q.Name, Brand: q.Brand, Model: q.Model, Specification: q.Specification, Limit: limit})
	if err != nil {
		return agentgoals.GoalProductResult{}, err
	}
	out := agentgoals.GoalProductResult{Platform: platform, Query: res.Query, SearchURL: res.SearchURL, ObservedAt: res.ObservedAt, Status: res.Status, Message: res.Message}
	for _, item := range res.Items {
		out.Items = append(out.Items, agentgoals.GoalProduct{ID: item.ID, Title: item.Title, URL: item.URL, Price: item.Price,
			PriceText: item.PriceText, PriceLabel: item.PriceLabel, Shop: item.Shop, Sales: item.Sales})
	}
	return out, nil
}
