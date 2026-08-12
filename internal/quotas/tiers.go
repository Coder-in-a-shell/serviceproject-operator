// Package quotas builds the ResourceQuota and LimitRange objects associated
// with each ServiceProject tier, and provides semantic (Quantity-aware)
// equality helpers so the controller can avoid no-op updates.
package quotas

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	infrav1alpha1 "github.com/Coder-in-a-shell/serviceproject-operator/api/v1alpha1"
)

// ResourceQuotaName and LimitRangeName are the fixed names used for the
// objects the controller manages inside a provisioned namespace.
const (
	ResourceQuotaName = "serviceproject-quota"
	LimitRangeName    = "serviceproject-limits"

	// ManagedByLabel marks resources owned by this controller so they can be
	// safely reconciled/deleted without touching user-created objects.
	ManagedByLabel      = "app.kubernetes.io/managed-by"
	ManagedByLabelValue = "serviceproject-operator"
)

// Profile describes the CPU/memory sizing of a tier. Quota is the hard cap
// for the whole namespace; the LimitRange derives per-container defaults
// from it (request = half of limit, capped at the quota).
type Profile struct {
	CPU    resource.Quantity
	Memory resource.Quantity
}

// Profiles holds the fixed tier -> sizing table.
var Profiles = map[infrav1alpha1.Tier]Profile{
	infrav1alpha1.TierSmall: {
		CPU:    resource.MustParse("2"),
		Memory: resource.MustParse("4Gi"),
	},
	infrav1alpha1.TierMedium: {
		CPU:    resource.MustParse("4"),
		Memory: resource.MustParse("8Gi"),
	},
	infrav1alpha1.TierLarge: {
		CPU:    resource.MustParse("8"),
		Memory: resource.MustParse("16Gi"),
	},
}

// DefaultTier is used whenever a ServiceProject does not specify one.
const DefaultTier = infrav1alpha1.TierSmall

// Resolve returns the profile for tier, falling back to DefaultTier when tier
// is empty or unrecognized. The bool return reports whether tier was known.
func Resolve(tier infrav1alpha1.Tier) (Profile, bool) {
	if tier == "" {
		tier = DefaultTier
	}
	p, ok := Profiles[tier]
	if !ok {
		return Profiles[DefaultTier], false
	}
	return p, true
}

func managedLabels(extra map[string]string) map[string]string {
	labels := map[string]string{ManagedByLabel: ManagedByLabelValue}
	for k, v := range extra {
		labels[k] = v
	}
	return labels
}

// BuildResourceQuota returns the desired ResourceQuota for tier in namespace.
func BuildResourceQuota(namespace string, tier infrav1alpha1.Tier) *corev1.ResourceQuota {
	profile, _ := Resolve(tier)
	return &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ResourceQuotaName,
			Namespace: namespace,
			Labels:    managedLabels(nil),
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{
				corev1.ResourceRequestsCPU:    profile.CPU,
				corev1.ResourceRequestsMemory: profile.Memory,
				corev1.ResourceLimitsCPU:      profile.CPU,
				corev1.ResourceLimitsMemory:   profile.Memory,
			},
		},
	}
}

// BuildLimitRange returns the desired LimitRange for tier in namespace. It
// sets sane per-container defaults: the default limit equals the full tier
// allotment (a single container may use the whole namespace budget) and the
// default request is half of that, so multiple containers can be scheduled
// without instantly exhausting the quota.
func BuildLimitRange(namespace string, tier infrav1alpha1.Tier) *corev1.LimitRange {
	profile, _ := Resolve(tier)

	halfCPU := profile.CPU.DeepCopy()
	halfCPU.SetMilli(halfCPU.MilliValue() / 2)

	halfMem := profile.Memory.DeepCopy()
	halfMem.Set(halfMem.Value() / 2)

	return &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{
			Name:      LimitRangeName,
			Namespace: namespace,
			Labels:    managedLabels(nil),
		},
		Spec: corev1.LimitRangeSpec{
			Limits: []corev1.LimitRangeItem{
				{
					Type: corev1.LimitTypeContainer,
					Default: corev1.ResourceList{
						corev1.ResourceCPU:    profile.CPU,
						corev1.ResourceMemory: profile.Memory,
					},
					DefaultRequest: corev1.ResourceList{
						corev1.ResourceCPU:    halfCPU,
						corev1.ResourceMemory: halfMem,
					},
				},
			},
		},
	}
}

// ResourceListEqual compares two ResourceLists using Quantity.Cmp instead of
// DeepEqual, since two Quantities can be semantically equal (e.g. "1000m" vs
// "1") while differing in their cached string representation.
func ResourceListEqual(a, b corev1.ResourceList) bool {
	if len(a) != len(b) {
		return false
	}
	for name, qa := range a {
		qb, ok := b[name]
		if !ok {
			return false
		}
		if qa.Cmp(qb) != 0 {
			return false
		}
	}
	return true
}

// ResourceQuotaSpecEqual reports whether two ResourceQuotaSpecs are
// semantically equal.
func ResourceQuotaSpecEqual(a, b corev1.ResourceQuotaSpec) bool {
	if !ResourceListEqual(a.Hard, b.Hard) {
		return false
	}
	if len(a.Scopes) != len(b.Scopes) {
		return false
	}
	for i := range a.Scopes {
		if a.Scopes[i] != b.Scopes[i] {
			return false
		}
	}
	return true
}

// LimitRangeSpecEqual reports whether two LimitRangeSpecs are semantically
// equal.
func LimitRangeSpecEqual(a, b corev1.LimitRangeSpec) bool {
	if len(a.Limits) != len(b.Limits) {
		return false
	}
	for i := range a.Limits {
		la, lb := a.Limits[i], b.Limits[i]
		if la.Type != lb.Type {
			return false
		}
		if !ResourceListEqual(la.Default, lb.Default) {
			return false
		}
		if !ResourceListEqual(la.DefaultRequest, lb.DefaultRequest) {
			return false
		}
		if !ResourceListEqual(la.Max, lb.Max) {
			return false
		}
		if !ResourceListEqual(la.Min, lb.Min) {
			return false
		}
		if !ResourceListEqual(la.MaxLimitRequestRatio, lb.MaxLimitRequestRatio) {
			return false
		}
	}
	return true
}

// ValidateTier returns an error if tier is set to something other than the
// known tiers (empty is allowed and treated as DefaultTier).
func ValidateTier(tier infrav1alpha1.Tier) error {
	if tier == "" {
		return nil
	}
	if _, ok := Profiles[tier]; !ok {
		return fmt.Errorf("unknown tier %q: must be one of small, medium, large", tier)
	}
	return nil
}
