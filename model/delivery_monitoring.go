package model

import "slices"

// MonitoringDeliveryStatuses are the public log states. Other internal statuses
// retain the legacy success/failure interpretation in the management API.
func MonitoringDeliveryStatuses() []string {
	return []string{"skipped", "superseded", "sending", "unknown", "rejected", "not_sent", "success", "failed"}
}

const SkippedByOrderPushPolicy = "skipped_by_order_push_policy"

func (l DeliveryLog) MonitoringStatus() string {
	if slices.Contains(MonitoringDeliveryStatuses(), l.Status) {
		return l.Status
	}
	if l.ResponseBody == SkippedByOrderPushPolicy {
		return "skipped"
	}
	if l.Success {
		return "success"
	}
	return "failed"
}

func (l DeliveryLog) CanRetryFromMonitor() bool {
	if l.CleanRecordID == 0 || l.Success {
		return false
	}
	switch l.MonitoringStatus() {
	case "rejected", "not_sent":
		return l.SourceCode == "qimai_order" && (l.DatasetKind == "sale" || l.DatasetKind == "refund")
	case "failed":
		return l.SourceCode == "bojun_order" || (l.SourceCode == "" && l.DestinationID == 0 && l.DatasetKind == "retail_order")
	}
	return false
}
