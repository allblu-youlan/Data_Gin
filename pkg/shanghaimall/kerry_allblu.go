package shanghaimall

import "context"

// PushHangzhouKerryAllblu uses the Hangzhou store's credentials and Bojun response contract.
func PushHangzhouKerryAllblu(ctx context.Context, order RetailOrder) (*PushResult, error) {
	cfg, err := kerryConfigForPrefix("BOJUN_KERRY_ALLBLU")
	if err != nil {
		return nil, err
	}
	result, err := pushKerry(ctx, cfg, order)
	if result != nil {
		result.Target = TargetHangzhouKerryAllblu
	}
	return result, err
}
