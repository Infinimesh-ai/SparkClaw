package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/xfeed"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// The xfeed domain over the link layer: the X 推荐 (For you) timeline of the
// owner's signed-in host browser, shown on the phone's page left of 今日.
// It reads through the Automation Script MCP server the mail userscripts
// use, so it is available exactly where mail browser automation is.
//
//   xfeed.list    {generation?, after?, refresh?} -> {source, generation, offset, posts[], next, has_more,
//                 loading, refreshing, fetched_at?, error?: {code, message}}
//   xfeed.replies {id, after?} -> {id, focal?, offset, replies[], next, has_more, loading, fetched_at?, error?}
//   xfeed.media   {key} -> {key, state: ready|loading|failed, object?: {object_id, size, content_type, sha256}, error?}
//   xfeed.reply   {request_id, post, to?, text} -> {request_id, state: sending|sent|failed, reply?, index?, error?}
//
// Both answer at once from what Gateway holds, one page at a time; reads in
// the browser run in the background (loading, refreshing) and the phone asks
// again until they end. after is Gateway's own position (the next of the page
// before), not X's cursor. Avatars and media are xm_ keys: xfeed.media
// fetches one from X's CDN into Gateway's cache, and object.read serves it
// (docs/xfeed-media-design.md). xfeed.reply posts a reply through X's own
// reply box in the background; the phone asks again with the same request
// id, which is never sent twice (docs/xfeed-reply-design.md).

// xfeedService assembles the feed reader once from the mail scripts
// configuration; nil when that is not configured.
func (s *Server) xfeedService() *xfeed.Service {
	s.xfeedOnce.Do(func() {
		scripts := s.cfg.Adapters.BrowserAutomation.MailScripts
		if !scripts.Configured() {
			return
		}
		config := xfeed.Config{Endpoint: scripts.Endpoint, TokenFile: scripts.TokenFile, SocketPath: scripts.SocketPath}
		if s.link != nil {
			config.Media.Dir = filepath.Join(s.link.opts.StateDir, "xfeed-media")
		}
		service, err := xfeed.New(config)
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
			args, err := linkArgs[xfeed.FeedArgs](raw)
			if err != nil {
				return nil, err
			}
			feed := s.xfeedService()
			if feed == nil {
				return nil, link.Errorf(contract.CodeUnsupportedCapability, "the X feed needs the host browser's Automation Script MCP server")
			}
			return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusOK, feed.Feed(args)))
		}},
		"xfeed.replies": {Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
			args, err := linkArgs[xfeed.RepliesArgs](raw)
			if err != nil {
				return nil, err
			}
			feed := s.xfeedService()
			if feed == nil {
				return nil, link.Errorf(contract.CodeUnsupportedCapability, "the X feed needs the host browser's Automation Script MCP server")
			}
			thread, err := feed.Replies(args)
			if err != nil {
				return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "bad_request", "message": err.Error()}}))
			}
			return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusOK, thread))
		}},
		"xfeed.media": {Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
			args, err := linkArgs[xfeed.MediaArgs](raw)
			if err != nil {
				return nil, err
			}
			feed := s.xfeedService()
			if feed == nil {
				return nil, link.Errorf(contract.CodeUnsupportedCapability, "the X feed needs the host browser's Automation Script MCP server")
			}
			state, err := feed.Media(args)
			if err != nil {
				return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "bad_request", "message": err.Error()}}))
			}
			return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusOK, state))
		}},
		"xfeed.reply": {Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
			args, err := linkArgs[xfeed.ReplyArgs](raw)
			if err != nil {
				return nil, err
			}
			feed := s.xfeedService()
			if feed == nil {
				return nil, link.Errorf(contract.CodeUnsupportedCapability, "the X feed needs the host browser's Automation Script MCP server")
			}
			state, err := feed.Reply(args)
			if err != nil {
				return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "bad_request", "message": err.Error()}}))
			}
			return s.linkDomainResult(req.Principal.DeviceID, reply(http.StatusOK, state))
		}},
	})
}

// linkOpenXMedia resolves an xm_ object id to a file in the X media cache.
func (s *Server) linkOpenXMedia(objectID string) (contract.AttachmentRef, string, error) {
	if feed := s.xfeedService(); feed != nil {
		if object, path, ok := feed.MediaFile(objectID); ok {
			return contract.AttachmentRef{ObjectID: object.ObjectID, Name: objectID, Size: object.Size, ContentType: object.ContentType, SHA256: object.SHA256}, path, nil
		}
	}
	return contract.AttachmentRef{}, "", link.Errorf(contract.CodeNotFound, "object not found")
}
