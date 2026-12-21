package openapiadapter

import "context"

type nativeInvocationKey struct{}

// WithNativeInvocation marks a server-side dispatch that already applied its
// own published contract. HTTP headers cannot create this marker.
func WithNativeInvocation(ctx context.Context) context.Context {
	return context.WithValue(ctx, nativeInvocationKey{}, true)
}

func IsNativeInvocation(ctx context.Context) bool {
	marked, _ := ctx.Value(nativeInvocationKey{}).(bool)
	return marked
}
