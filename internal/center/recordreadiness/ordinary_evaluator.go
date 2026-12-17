package recordreadiness

import (
	"context"
	"crypto/sha256"
)

// OrdinaryEvaluator adds the ordinary local deployment's live qualification to
// an existing registry without changing the registry used by other profiles.
type OrdinaryEvaluator struct {
	base          *Registry
	qualification func(context.Context) ([32]byte, error)
	authority     func(context.Context) ([32]byte, bool, bool)
	search        func(context.Context) error
	activity      func(context.Context) error
}

func NewOrdinaryEvaluator(base *Registry, qualification *OrdinaryQualification, authority func(context.Context) ([32]byte, bool, bool), search, activity func(context.Context) error) *OrdinaryEvaluator {
	evaluator := &OrdinaryEvaluator{base: base, authority: authority, search: search, activity: activity}
	if qualification != nil {
		evaluator.qualification = qualification.Observe
	}
	return evaluator
}

type ordinaryObservation struct {
	qualification [32]byte
	authority     [32]byte
	qualified     bool
	membership    bool
	witness       bool
}

func (evaluator *OrdinaryEvaluator) observe(ctx context.Context) ordinaryObservation {
	var observation ordinaryObservation
	if evaluator.qualification != nil {
		identity, err := evaluator.qualification(ctx)
		observation.qualification = identity
		observation.qualified = err == nil && identity != ([32]byte{})
	}
	if evaluator.authority != nil {
		observation.authority, observation.membership, observation.witness = evaluator.authority(ctx)
	}
	return observation
}

func (observation ordinaryObservation) ready() bool {
	return observation.qualified && observation.authority != ([32]byte{}) && observation.membership && observation.witness
}

func (observation ordinaryObservation) identity() [32]byte {
	hash := sha256.New()
	_, _ = hash.Write([]byte("houfeng-ordinary-deletion-readiness/v1\x00"))
	_, _ = hash.Write(observation.qualification[:])
	_, _ = hash.Write(observation.authority[:])
	var identity [32]byte
	copy(identity[:], hash.Sum(nil))
	return identity
}

// Evaluate takes one shared observation for all ordinary rows in the matrix.
func (evaluator *OrdinaryEvaluator) Evaluate(ctx context.Context) (StatusMatrix, error) {
	matrix, _, err := evaluator.evaluate(ctx)
	return matrix, err
}

func (evaluator *OrdinaryEvaluator) evaluate(ctx context.Context) (StatusMatrix, ordinaryObservation, error) {
	if ctx == nil || evaluator == nil || evaluator.base == nil {
		return StatusMatrix{}, ordinaryObservation{}, ErrReadinessUnavailable
	}
	if err := ctx.Err(); err != nil {
		return StatusMatrix{}, ordinaryObservation{}, err
	}
	observation := evaluator.observe(ctx)
	matrix, err := evaluateMatrix(ctx, func(ctx context.Context, kind CapabilityKind) CapabilityStatus {
		return evaluator.evaluateKind(ctx, kind, observation)
	})
	if err := ctx.Err(); err != nil {
		return StatusMatrix{}, ordinaryObservation{}, err
	}
	if err != nil {
		return StatusMatrix{}, ordinaryObservation{}, err
	}
	return matrix, observation, nil
}

func (evaluator *OrdinaryEvaluator) evaluateKind(ctx context.Context, kind CapabilityKind, observation ordinaryObservation) CapabilityStatus {
	family := familyOf(kind)
	qualified := observation.ready() && !nilCapability(evaluator.base.membership) && !nilCapability(evaluator.base.witness)
	switch family {
	case "recovery":
		adapter, registered := evaluator.base.recovery[kind]
		if !registered {
			// Search and activity require their original runtime registrations.
			if evaluator.qualification == nil || kind == CapabilityRecoveryRecordSearch || kind == CapabilityRecoveryRecordActivityProjection || kind == CapabilityRecoveryRecordAttachments {
				return missingStatus(kind, family)
			}
		}
		healthy := qualified
		if registered {
			healthy = adapter.Health(ctx) == nil && healthy
		}
		if registered && kind == CapabilityRecoveryRecordSearch {
			probeHealthy := evaluator.search != nil && evaluator.search(ctx) == nil
			healthy = healthy && probeHealthy
		}
		if registered && kind == CapabilityRecoveryRecordActivityProjection {
			probeHealthy := evaluator.activity != nil && evaluator.activity(ctx) == nil
			healthy = healthy && probeHealthy
		}
		if !healthy {
			return CapabilityStatus{kind: kind, family: family, reason: CapabilityReasonUnhealthy, version: CapabilityContractVersionV1}
		}
		return presentStatus(kind, family, CapabilityContractVersionV1)
	case "authority":
		present := !nilCapability(evaluator.base.membership)
		healthy := observation.membership
		if kind == CapabilityAuthorityWitness {
			present = !nilCapability(evaluator.base.witness)
			healthy = observation.witness
		}
		if !present {
			return missingStatus(kind, family)
		}
		if !healthy {
			return CapabilityStatus{kind: kind, family: family, reason: CapabilityReasonClosed, version: CapabilityContractVersionV1}
		}
		return presentStatus(kind, family, CapabilityContractVersionV1)
	case "backup", "restore":
		adapter := evaluator.base.backup
		if kind == CapabilityRestoreReplay {
			adapter = evaluator.base.restore
		}
		if evaluator.qualification == nil && nilCapability(adapter) {
			return missingStatus(kind, family)
		}
		if !nilCapability(adapter) && adapter.Health(ctx) != nil {
			return CapabilityStatus{kind: kind, family: family, reason: CapabilityReasonUnhealthy, version: adapter.Version()}
		}
		if !qualified {
			return CapabilityStatus{kind: kind, family: family, reason: CapabilityReasonUnhealthy, version: CapabilityContractVersionV1}
		}
		return presentStatus(kind, family, CapabilityContractVersionV1)
	default:
		return evaluator.base.evaluateKind(ctx, kind)
	}
}

// RequireNewDeletion evaluates afresh and checks the same generation again
// before returning its stable identity for binding an unissued preview.
func (evaluator *OrdinaryEvaluator) RequireNewDeletion(ctx context.Context) ([32]byte, error) {
	matrix, initial, err := evaluator.evaluate(ctx)
	if err != nil {
		return [32]byte{}, err
	}
	if matrix.PermanentDelete() != PermanentDeleteEnabled || !initial.ready() {
		return [32]byte{}, ErrReadinessUnavailable
	}
	current := evaluator.observe(ctx)
	if err := ctx.Err(); err != nil {
		return [32]byte{}, err
	}
	if !current.ready() || current.qualification != initial.qualification || current.authority != initial.authority {
		return [32]byte{}, ErrReadinessUnavailable
	}
	return initial.identity(), nil
}
