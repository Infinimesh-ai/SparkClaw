package goals

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func TestWatchSpecFromModel(t *testing.T) {
	if watchSpec(goalWatchOut{Channel: ""}) != nil {
		t.Fatal("no channel must keep the current spec")
	}
	if s := watchSpec(goalWatchOut{Channel: goal.ChannelSearch}); s == nil || s.Channel != goal.ChannelSearch {
		t.Fatalf("search = %#v", s)
	}
	if s := watchSpec(goalWatchOut{Channel: goal.ChannelMail, MailKeywords: []string{"Acme"}}); s == nil || s.Keywords[0] != "Acme" {
		t.Fatalf("mail = %#v", s)
	}
	s := watchSpec(goalWatchOut{Channel: goal.ChannelShopping, Product: goal.ProductQuery{Brand: "罗技", Model: "G304"}, Platforms: []string{goal.PlatformJD}})
	if s == nil || s.Product.Model != "G304" || s.Platforms[0] != goal.PlatformJD {
		t.Fatalf("shopping = %#v", s)
	}
}

// The schema offers exactly the registered channels and platforms.
func TestWatchItemSchemaChannels(t *testing.T) {
	props := map[string]any{}
	source := false
	for _, p := range goalOutputProperties()["watch_items"].(map[string]any)["items"].(map[string]any)["properties"].(modelrouter.OrderedProperties) {
		if p.Name == "channel" && !source {
			t.Fatal("the channel is asked before the source")
		}
		source = source || p.Name == "source"
		props[p.Name] = p.Schema
	}
	channels := props["channel"].(map[string]any)["enum"].([]string)
	if len(channels) != len(goal.Channels)+1 || channels[2] != goal.ChannelShopping {
		t.Fatalf("channels = %v", channels)
	}
	if _, ok := props["url"]; ok {
		t.Fatal("watch items still take a page URL")
	}
}
