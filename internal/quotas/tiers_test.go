package quotas

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	infrav1alpha1 "github.com/Coder-in-a-shell/serviceproject-operator/api/v1alpha1"
)

func TestResolveKnownTiers(t *testing.T) {
	cases := []struct {
		tier       infrav1alpha1.Tier
		wantCPU    string
		wantMemory string
	}{
		{infrav1alpha1.TierSmall, "2", "4Gi"},
		{infrav1alpha1.TierMedium, "4", "8Gi"},
		{infrav1alpha1.TierLarge, "8", "16Gi"},
	}
	for _, c := range cases {
		p, ok := Resolve(c.tier)
		if !ok {
			t.Fatalf("Resolve(%s): expected known tier", c.tier)
		}
		if p.CPU.Cmp(resource.MustParse(c.wantCPU)) != 0 {
			t.Errorf("Resolve(%s).CPU = %s, want %s", c.tier, p.CPU.String(), c.wantCPU)
		}
		if p.Memory.Cmp(resource.MustParse(c.wantMemory)) != 0 {
			t.Errorf("Resolve(%s).Memory = %s, want %s", c.tier, p.Memory.String(), c.wantMemory)
		}
	}
}

func TestResolveEmptyDefaultsToSmall(t *testing.T) {
	p, ok := Resolve("")
	if !ok {
		t.Fatalf("Resolve(\"\") should report the default tier as known")
	}
	want := Profiles[infrav1alpha1.TierSmall]
	if p.CPU.Cmp(want.CPU) != 0 || p.Memory.Cmp(want.Memory) != 0 {
		t.Errorf("Resolve(\"\") = %+v, want default profile %+v", p, want)
	}
}

func TestResolveUnknownTierFallsBackAndReportsFalse(t *testing.T) {
	p, ok := Resolve("xl")
	if ok {
		t.Fatalf("Resolve(\"xl\") should report unknown tier")
	}
	want := Profiles[DefaultTier]
	if p.CPU.Cmp(want.CPU) != 0 {
		t.Errorf("Resolve(\"xl\") did not fall back to default profile")
	}
}

func TestValidateTier(t *testing.T) {
	if err := ValidateTier(""); err != nil {
		t.Errorf("ValidateTier(\"\") = %v, want nil", err)
	}
	if err := ValidateTier(infrav1alpha1.TierMedium); err != nil {
		t.Errorf("ValidateTier(medium) = %v, want nil", err)
	}
	if err := ValidateTier("huge"); err == nil {
		t.Errorf("ValidateTier(huge) = nil, want error")
	}
}

func TestResourceListEqualIsSemanticNotSyntactic(t *testing.T) {
	a := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1000m")}
	b := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}
	if !ResourceListEqual(a, b) {
		t.Errorf("ResourceListEqual(1000m, 1) = false, want true (semantically equal quantities)")
	}

	c := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}
	if ResourceListEqual(a, c) {
		t.Errorf("ResourceListEqual(1000m, 2) = true, want false")
	}
}

func TestResourceListEqualDifferentLengths(t *testing.T) {
	a := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}
	b := corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("1"),
		corev1.ResourceMemory: resource.MustParse("1Gi"),
	}
	if ResourceListEqual(a, b) {
		t.Errorf("ResourceListEqual with different lengths = true, want false")
	}
}

func TestResourceQuotaSpecEqual(t *testing.T) {
	q1 := BuildResourceQuota("ns", infrav1alpha1.TierSmall)
	q2 := BuildResourceQuota("ns", infrav1alpha1.TierSmall)
	// Reconstruct with a differently-formatted but equal quantity.
	q2.Spec.Hard[corev1.ResourceRequestsCPU] = resource.MustParse("2000m")

	if !ResourceQuotaSpecEqual(q1.Spec, q2.Spec) {
		t.Errorf("ResourceQuotaSpecEqual = false, want true for semantically equal specs")
	}

	q3 := BuildResourceQuota("ns", infrav1alpha1.TierMedium)
	if ResourceQuotaSpecEqual(q1.Spec, q3.Spec) {
		t.Errorf("ResourceQuotaSpecEqual = true, want false for small vs medium tier")
	}
}

func TestLimitRangeSpecEqual(t *testing.T) {
	l1 := BuildLimitRange("ns", infrav1alpha1.TierLarge)
	l2 := BuildLimitRange("ns", infrav1alpha1.TierLarge)
	if !LimitRangeSpecEqual(l1.Spec, l2.Spec) {
		t.Errorf("LimitRangeSpecEqual = false, want true for identically built specs")
	}

	l3 := BuildLimitRange("ns", infrav1alpha1.TierSmall)
	if LimitRangeSpecEqual(l1.Spec, l3.Spec) {
		t.Errorf("LimitRangeSpecEqual = true, want false for large vs small tier")
	}
}

func TestBuildLimitRangeDefaultRequestIsHalfOfDefault(t *testing.T) {
	lr := BuildLimitRange("ns", infrav1alpha1.TierMedium)
	item := lr.Spec.Limits[0]

	wantReqCPU := resource.MustParse("2")
	if item.DefaultRequest.Cpu().Cmp(wantReqCPU) != 0 {
		t.Errorf("DefaultRequest CPU = %s, want %s", item.DefaultRequest.Cpu().String(), wantReqCPU.String())
	}

	wantReqMem := resource.MustParse("4Gi")
	if item.DefaultRequest.Memory().Cmp(wantReqMem) != 0 {
		t.Errorf("DefaultRequest Memory = %s, want %s", item.DefaultRequest.Memory().String(), wantReqMem.String())
	}
}

func TestBuildResourceQuotaNamesAndLabels(t *testing.T) {
	q := BuildResourceQuota("acme", infrav1alpha1.TierSmall)
	if q.Name != ResourceQuotaName {
		t.Errorf("Name = %s, want %s", q.Name, ResourceQuotaName)
	}
	if q.Namespace != "acme" {
		t.Errorf("Namespace = %s, want acme", q.Namespace)
	}
	if q.Labels[ManagedByLabel] != ManagedByLabelValue {
		t.Errorf("missing managed-by label")
	}
}
