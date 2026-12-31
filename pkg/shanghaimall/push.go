package shanghaimall

import (
	"context"
	"fmt"
)

// PushWithParams uses request-local store identifiers. URLs and credentials
// always come from the server configuration, never the route payload.
func PushWithParams(ctx context.Context, target Target, order RetailOrder, params map[string]string) (*PushResult, error) {
	if params["env_prefix"] == "" {
		return nil, fmt.Errorf("missing credential profile for %q", target)
	}
	settings := storeSettings{prefix: params["env_prefix"], params: params}
	switch target {
	case TargetKerry:
		cfg, err := settings.kerry()
		if err != nil {
			return nil, err
		}
		return pushKerry(ctx, cfg, order)
	case TargetSyandata:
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
