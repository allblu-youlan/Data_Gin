package openapiadapter

import "context"

type nativeInvocationKey struct{}
type sourceResponseKey struct{}

// WithSourceResponse allows the server-side contract mapper to see optional
// source fields. Only the published projection is written to the HTTP caller.
func WithSourceResponse(ctx context.Context) context.Context {
	return context.WithValue(ctx, sourceResponseKey{}, true)
}

func IsSourceResponse(ctx context.Context) bool {
	marked, _ := ctx.Value(sourceResponseKey{}).(bool)
	return marked
}

// WithNativeInvocation marks a server-side dispatch that already applied its
// own published contract. HTTP headers cannot create this marker.
func WithNativeInvocation(ctx context.Context) context.Context {
	return context.WithValue(WithSourceResponse(ctx), nativeInvocationKey{}, true)
}

func IsNativeInvocation(ctx context.Context) bool {
	marked, _ := ctx.Value(nativeInvocationKey{}).(bool)
	return marked
}
