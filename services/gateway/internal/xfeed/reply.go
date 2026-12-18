package xfeed

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// Replying to a post from the phone (docs/xfeed-reply-design.md). The
// userscript presses the post's reply button in the X tab, puts the text in
// X's own composer, presses 回复 and confirms from X's CreateTweet response,
// so the request is the one X's web client sends when the owner replies by
// hand. A send runs in the background on the replies queue and tab; the
// phone asks again with the same request id until it is sent or failed, and
// a request id is never sent twice.

const (
	// MaxReplyText is the longest reply Gateway passes on (UTF-16 units, as
	// the script counts); X applies its own, usually shorter, limit.
	MaxReplyText = 25000
	maxSends     = 64
	sendTTL      = time.Hour
)

var requestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// ReplyArgs is a phone's xfeed.reply request: Text in reply to To (default
// Post), from the page of the opened post Post.
type ReplyArgs struct {
	RequestID string `json:"request_id"`
	Post      string `json:"post"`
	To        string `json:"to,omitempty"`
	Text      string `json:"text"`
}

// ReplyState is where one send stands. A sent reply carries its place in the
// post's replies: Index is where Gateway put it (-1 when it holds none).
type ReplyState struct {
	RequestID string   `json:"request_id"`
	State     string   `json:"state"`
	Reply     *Reply   `json:"reply,omitempty"`
	Index     *int     `json:"index,omitempty"`
	Error     *Problem `json:"error,omitempty"`
}

const (
	SendSending = "sending"
	SendSent    = "sent"
	SendFailed  = "failed"
)

// ErrReplyConflict is a request id asked again with other arguments.
var ErrReplyConflict = errors.New("request_id was already used for another reply")

type sendState struct {
	args  ReplyArgs
	state ReplyState
	at    time.Time
}

func (a ReplyArgs) normalized() (ReplyArgs, error) {
	a.Text = strings.TrimSpace(a.Text)
	if a.To == "" {
		a.To = a.Post
	}
	switch {
	case !requestID.MatchString(a.RequestID):
		return a, errors.New("request_id must be 16 to 64 letters, digits, '-' or '_'")
	case !postID.MatchString(a.Post) || !postID.MatchString(a.To):
		return a, ErrBadID
	case a.Text == "":
		return a, errors.New("text must not be empty")
	case len(utf16.Encode([]rune(a.Text))) > MaxReplyText:
		return a, errors.New("text is too long")
	}
	return a, nil
}

// Reply starts a send, or answers where an earlier one with the same request
// id stands.
func (s *Service) Reply(args ReplyArgs) (ReplyState, error) {
	args, err := args.normalized()
	if err != nil {
		return ReplyState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneSendsLocked(now)
	if held := s.sends[args.RequestID]; held != nil {
		if held.args != args {
			return ReplyState{}, ErrReplyConflict
		}
		return held.state, nil
	}
	send := &sendState{args: args, at: now, state: ReplyState{RequestID: args.RequestID, State: SendSending}}
	s.sends[args.RequestID] = send
	switch {
	case s.pausedLocked(now) != nil:
		send.fail(s.pausedLocked(now))
	case !s.enqueueLocked(s.replyLane, "reply:"+args.RequestID, func(ctx context.Context) { s.send(ctx, send) }):
		send.fail(problemf("x_unavailable", "后端浏览器正忙，请稍后再试。"))
	}
	return send.state, nil
}

func (send *sendState) fail(problem *Problem) {
	send.state.State = SendFailed
	send.state.Error = problem
}

// pruneSendsLocked forgets finished sends older than an hour, and the oldest
// finished ones past maxSends.
func (s *Service) pruneSendsLocked(now time.Time) {
	var done []string
	for id, send := range s.sends {
		if send.state.State == SendSending {
			continue
		}
		if now.Sub(send.at) > sendTTL {
			delete(s.sends, id)
			continue
		}
		done = append(done, id)
	}
	if len(s.sends) < maxSends {
		return
	}
	sort.Slice(done, func(i, j int) bool { return s.sends[done[i]].at.Before(s.sends[done[j]].at) })
	for _, id := range done {
		if len(s.sends) < maxSends {
			return
		}
		delete(s.sends, id)
	}
}

func (s *Service) send(ctx context.Context, send *sendState) {
	args := send.args
	value, problem := s.call(ctx, s.replyLane, replyHandler, map[string]any{"id": args.To, "text": args.Text})
	var reply Post
	if problem == nil {
		reply, problem = decodeSent(value, s.media)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if problem != nil {
		send.fail(problem)
		slog.Warn("X reply failed", "post", args.Post, "to", args.To, "code", problem.Code, "message", problem.Message)
		return
	}
	placed, index := s.placeLocked(args.Post, args.To, reply)
	send.state.State = SendSent
	send.state.Reply = &placed
	send.state.Index = &index
	slog.Info("X reply sent", "post", args.Post, "to", args.To, "reply", reply.ID)
	s.prefetchPosts(reply)
}

// placeLocked puts a sent reply into the post's replies Gateway holds, where
// X shows it: a reply to the post starts a thread at the top, a reply to a
// reply goes after the last reply of that thread. It answers the reply with
// its thread and depth and the index, -1 when the replies are not held.
func (s *Service) placeLocked(postID, to string, post Post) (Reply, int) {
	reply := Reply{Post: post, ReplyTo: to, ThreadID: post.ID}
	t := s.threads[postID]
	if t == nil || !t.loaded {
		if to != postID {
			reply.Depth = 1
		}
		return reply, -1
	}
	for i, r := range t.replies {
		if r.ID == post.ID {
			return r, i
		}
	}
	index := 0
	if to != postID {
		at := -1
		for i, r := range t.replies {
			if r.ID == to {
				at = i
				break
			}
		}
		if at < 0 {
			reply.Depth = 1
			return reply, -1
		}
		reply.ThreadID, reply.Depth = t.replies[at].ThreadID, 1
		index = at + 1
		for index < len(t.replies) && t.replies[index].ThreadID == reply.ThreadID {
			index++
		}
	}
	t.replies = append(t.replies[:index], append([]Reply{reply}, t.replies[index:]...)...)
	t.seen[post.ID] = true
	return reply, index
}

func decodeSent(raw json.RawMessage, media *mediaStore) (Post, *Problem) {
	var value struct {
		Reply *rawPost `json:"reply"`
	}
	if err := json.Unmarshal(raw, &value); err != nil || value.Reply == nil {
		return Post{}, problemf("x_reply_unconfirmed", "X 页面脚本没有返回发出的评论，请在 X 上查看是否已发出。")
	}
	post, ok := value.Reply.post(media)
	if !ok {
		return Post{}, problemf("x_reply_unconfirmed", "X 页面脚本返回的评论无法识别，请在 X 上查看是否已发出。")
	}
	return post, nil
}
