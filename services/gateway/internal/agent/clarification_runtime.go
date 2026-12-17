package agent

import "context"

type sourceMessageIDKey struct{}
type sourceMessageFilesUnavailableKey struct{}

func WithSourceMessageFilesUnavailable(ctx context.Context, missing bool) context.Context {
	return context.WithValue(ctx, sourceMessageFilesUnavailableKey{}, missing)
}

// WithSourceMessageID preserves an admitted owner's message identity.
func WithSourceMessageID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, sourceMessageIDKey{}, id)
}
