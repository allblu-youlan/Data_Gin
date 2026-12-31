package shanghaimall

import (
	"context"
	"fmt"
)

func Push(ctx context.Context, target Target, order RetailOrder) (*PushResult, error) {
	return PushWithParams(ctx, target, order, nil)
}

// PushWithParams uses request-local store identifiers. URLs and credentials
// always come from the server configuration, never the route payload.
func PushWithParams(ctx context.Context, target Target, order RetailOrder, params map[string]string) (*PushResult, error) {
	settings := newStoreSettings(target, params)
	switch target {
	case TargetJialiCheng:
		return pushKerry(ctx, settings.kerry(), order)
	case TargetPanlong, TargetXintiandi:
		return pushSyandata(ctx, target, settings.syandata(), order)
	case TargetQiantan:
		return pushXian(ctx, settings.qiantan(), order)
	case TargetShangsheng:
		return pushShangsheng(ctx, settings.shangsheng(), order)
	case TargetXinjiaCenter:
		return pushXinjiaCenter(ctx, settings.xinjia(), order)
	default:
		return nil, fmt.Errorf("unsupported shanghai mall target %q", target)
	}
}
