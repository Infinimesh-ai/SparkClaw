package xfeed

import (
	"errors"
	"strings"
	"testing"
)

func replyArgs(id, post, to, text string) ReplyArgs {
	return ReplyArgs{RequestID: "request-" + id + "-0123456789", Post: post, To: to, Text: text}
}

func TestReplyChecksItsArguments(t *testing.T) {
	s := newService(t, &fakeExtension{registered: true, installed: ready()})
	for _, args := range []ReplyArgs{
		{RequestID: "short", Post: "42", Text: "hi"},
		replyArgs("a", "x42", "", "hi"),
		replyArgs("a", "42", "1/2", "hi"),
		replyArgs("a", "42", "", "  \n "),
		replyArgs("a", "42", "", strings.Repeat("长", MaxReplyText+1)),
		replyArgs("a", "42", "", strings.Repeat("😀", MaxReplyText/2+1)),
	} {
		if _, err := s.Reply(args); err == nil {
			t.Fatalf("Reply(%+v) passed", args)
		}
	}
}

func TestReplySendsOnceAndAnswersItsState(t *testing.T) {
	block := make(chan struct{})
	fake := &fakeExtension{registered: true, installed: ready(), replyBlock: block}
	s := newService(t, fake)
	args := replyArgs("a", "42", "", "  好文章  ")
	first, err := s.Reply(args)
	if err != nil || first.State != SendSending || first.Reply != nil {
		t.Fatalf("first = %+v, %v", first, err)
	}
	again, _ := s.Reply(args)
	if again.State != SendSending {
		t.Fatalf("again = %+v", again)
	}
	if _, err := s.Reply(replyArgs("a", "42", "", "另一句")); !errors.Is(err, ErrReplyConflict) {
		t.Fatalf("same id, other text: %v", err)
	}
	close(block)
	s.wait()
	done, _ := s.Reply(args)
	if done.State != SendSent || done.Reply == nil || done.Reply.Text != "好文章" || done.Reply.ReplyTo != "42" || done.Index == nil || *done.Index != -1 {
		t.Fatalf("done = %+v", done)
	}
	// Asking again reads the state; it never sends twice.
	s.Reply(args)
	s.wait()
	calls := fake.handlerCalls(replyHandler)
	if len(calls) != 1 || calls[0]["params"].(map[string]any)["text"] != "好文章" || calls[0]["params"].(map[string]any)["id"] != "42" ||
		calls[0]["timeoutMs"].(float64) != 25000 {
		t.Fatalf("reply calls = %+v", calls)
	}
}

func TestSentRepliesArePlacedInTheThread(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready()}
	s := newService(t, fake)
	s.Replies(RepliesArgs{ID: "42"})
	s.wait()
	held, _ := s.Replies(RepliesArgs{ID: "42"})
	thread := held.Replies[0].ThreadID

	// A reply to the post starts a thread at the top.
	s.Reply(replyArgs("a", "42", "", "to the post"))
	s.wait()
	top, _ := s.Reply(replyArgs("a", "42", "", "to the post"))
	if *top.Index != 0 || top.Reply.Depth != 0 || top.Reply.ThreadID != top.Reply.ID {
		t.Fatalf("top = %+v index %d", top.Reply, *top.Index)
	}
	// A reply to the first reply goes after the last reply of its thread.
	s.Reply(replyArgs("b", "42", held.Replies[0].ID, "to a reply"))
	s.wait()
	in, _ := s.Reply(replyArgs("b", "42", held.Replies[0].ID, "to a reply"))
	if *in.Index != 3 || in.Reply.Depth != 1 || in.Reply.ThreadID != thread {
		t.Fatalf("in thread = %+v index %d", in.Reply, *in.Index)
	}
	got, _ := s.Replies(RepliesArgs{ID: "42"})
	if got.Replies[0].ID != top.Reply.ID || got.Replies[3].ID != in.Reply.ID || got.Replies[4].ThreadID == thread {
		t.Fatalf("thread now = %+v", got.Replies[:5])
	}
	// A reply to a reply Gateway does not hold has no place.
	s.Reply(replyArgs("c", "42", "777", "elsewhere"))
	s.wait()
	away, _ := s.Reply(replyArgs("c", "42", "777", "elsewhere"))
	if *away.Index != -1 || away.Reply.Depth != 1 {
		t.Fatalf("away = %+v", away)
	}
}

func TestReplyFailures(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), callError: "x_reply_rejected: X 没有发出这条评论：Status is a duplicate."}
	s := newService(t, fake)
	s.Reply(replyArgs("a", "42", "", "hi"))
	s.wait()
	got, _ := s.Reply(replyArgs("a", "42", "", "hi"))
	if got.State != SendFailed || got.Error == nil || got.Error.Code != "x_reply_rejected" || !strings.Contains(got.Error.Message, "duplicate") {
		t.Fatalf("rejected = %+v", got)
	}
	// A timed-out send is unconfirmed, never sent again.
	fake.set(func(f *fakeExtension) { f.callError, f.status = "", "timed_out" })
	s.Reply(replyArgs("b", "42", "", "hi"))
	s.wait()
	got, _ = s.Reply(replyArgs("b", "42", "", "hi"))
	if got.State != SendFailed || got.Error.Code != "x_reply_unconfirmed" || len(fake.handlerCalls(replyHandler)) != 2 {
		t.Fatalf("timed out = %+v", got)
	}
	// So is a document that went away under it.
	fake.set(func(f *fakeExtension) { f.status = "cancelled" })
	s.Reply(replyArgs("c", "42", "", "hi"))
	s.wait()
	got, _ = s.Reply(replyArgs("c", "42", "", "hi"))
	if got.Error == nil || got.Error.Code != "x_reply_unconfirmed" || len(fake.handlerCalls(replyHandler)) != 3 {
		t.Fatalf("cancelled = %+v", got)
	}
	// A page that is still opening the post is asked once more: nothing was typed yet.
	fake.set(func(f *fakeExtension) { f.status = ""; f.loadingCalls = 1 })
	s.Reply(replyArgs("d", "42", "", "hi"))
	s.wait()
	got, _ = s.Reply(replyArgs("d", "42", "", "hi"))
	if got.State != SendSent || len(fake.handlerCalls(replyHandler)) != 5 {
		t.Fatalf("after loading = %+v calls %d", got, len(fake.handlerCalls(replyHandler)))
	}
}
