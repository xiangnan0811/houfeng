package adapters

import "houfeng/internal/center/evidence"

// RecoveryDescriptor returns the production descriptor without constructing a
// source adapter. Restored snapshots must be checked without live sources.
func RecoveryDescriptor(key evidence.KindKey) (evidence.Descriptor, error) {
	switch key {
	case evidence.IPQualityReportV1Key():
		return ipQualityDescriptor(), nil
	case evidence.MonitoringHostV1Key(), evidence.MonitoringProbeV2Key():
		return monitoringDescriptor(key), nil
	case evidence.MonitoringEventV2Key():
		return monitoringEventDescriptor(), nil
	case evidence.SubscriptionCostV1Key():
		return subscriptionCostDescriptor(), nil
	case evidence.CommandAuditV1Key():
		return commandAuditDescriptor(), nil
	case evidence.ComparisonResultV1Key():
		kind, err := evidence.NewComparisonResultKind()
		if err != nil {
			return evidence.Descriptor{}, err
		}
		return kind.Descriptor(), nil
	default:
		return evidence.Descriptor{}, evidence.ErrInvalidKindDescriptor
	}
}
