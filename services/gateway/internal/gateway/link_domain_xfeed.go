package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/xfeed"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// The xfeed domain over the link layer: the X 推荐 (For you) timeline of the
// owner's signed-in host browser, shown on the phone's page left of 今日.
// It reads through the Automation Script MCP server the mail userscripts
// use, so it is available exactly where mail browser automation is.
//
//   xfeed.list {refresh?: bool} -> {source, posts[], fetched_at?, refreshing, error?: {code, message}}
//
// The answer is the last read; a read runs in the background (refreshing),
// and the phone asks again until it ends.

type linkXFeedArgs struct {
	Refresh bool `json:"refresh,omitempty"`
}

// xfeedService assembles the feed reader once from the mail scripts
// configuration; nil when that is not configured.
func (s *Server) xfeedService() *xfeed.Service {
	s.xfeedOnce.Do(func() {
		scripts := s.cfg.Adapters.BrowserAutomation.MailScripts
		if !scripts.Configured() {
			return
		}
		service, err := xfeed.New(xfeed.Config{Endpoint: scripts.Endpoint, TokenFile: scripts.TokenFile, SocketPath: scripts.SocketPath})
		if err != nil {
			slog.Warn("X feed is unavailable", "error", err)
			return
		}
		s.xfeed = service
	})
	return s.xfeed
}

func init() {
	registerLinkDomain("xfeed", map[string]linkDomainMethod{
		"xfeed.list": {Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
			args, err := linkArgs[linkXFeedArgs](raw)
			if err != nil {
				return nil, err
			}
			feed := s.xfeedService()
			if feed == nil {
				return nil, link.Errorf(contract.CodeUnsupportedCapability, "the X feed needs the host browser's Automation Script MCP server")
			}
			return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusOK, feed.Feed(args.Refresh)))
		}},
	})
}
