package controllers

import (
	"context"
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	infrav1alpha1 "github.com/Coder-in-a-shell/serviceproject-operator/api/v1alpha1"
	"github.com/Coder-in-a-shell/serviceproject-operator/internal/quotas"
)

// fakeHelm is an in-memory helm.Interface stub used to test controller
// behaviour (install/upgrade/uninstall calls, content-hash gating) without a
// real cluster or Tiller/Helm storage backend.
type fakeHelm struct {
	installs   int
	upgrades   int
	uninstalls int
	revision   int
	lastValues map[string]interface{}
	installed  map[string]bool
	failNext   error
}

func newFakeHelm() *fakeHelm {
	return &fakeHelm{installed: map[string]bool{}}
}

func (f *fakeHelm) EnsureRelease(_ context.Context, releaseName, _ string, _ string, values map[string]interface{}) (int, error) {
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return 0, err
	}
	f.lastValues = values
	if f.installed[releaseName] {
		f.upgrades++
	} else {
		f.installs++
		f.installed[releaseName] = true
	}
	f.revision++
	return f.revision, nil
}

func (f *fakeHelm) Uninstall(_ context.Context, releaseName, _ string) error {
	f.uninstalls++
	delete(f.installed, releaseName)
	return nil
}

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := infrav1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

func newReconciler(t *testing.T, objs ...client.Object) (*ServiceProjectReconciler, *fakeHelm) {
	t.Helper()
	scheme := newScheme(t)
	fh := newFakeHelm()
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(&infrav1alpha1.ServiceProject{}).
		Build()
	return &ServiceProjectReconciler{Client: c, Scheme: scheme, Helm: fh}, fh
}

func reconcile(t *testing.T, r *ServiceProjectReconciler, name string) ctrl.Result {
	t.Helper()
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: name}})
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	return res
}

func TestReconcileProvisionsNamespaceQuotaAndLimitRange(t *testing.T) {
	sp := &infrav1alpha1.ServiceProject{
		ObjectMeta: metav1.ObjectMeta{Name: "team-a"},
		Spec:       infrav1alpha1.ServiceProjectSpec{Tier: infrav1alpha1.TierMedium},
	}
	r, _ := newReconciler(t, sp)

	// First reconcile only adds the finalizer.
	reconcile(t, r, "team-a")
	// Second reconcile does the actual provisioning.
	reconcile(t, r, "team-a")

	ctx := context.Background()

	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: "team-a"}, &ns); err != nil {
		t.Fatalf("expected namespace to be created: %v", err)
	}
	if ns.Labels[quotas.ManagedByLabel] != quotas.ManagedByLabelValue {
		t.Errorf("namespace missing managed-by label")
	}

	var rq corev1.ResourceQuota
	if err := r.Get(ctx, client.ObjectKey{Name: quotas.ResourceQuotaName, Namespace: "team-a"}, &rq); err != nil {
		t.Fatalf("expected resourcequota to be created: %v", err)
	}
	want := quotas.BuildResourceQuota("team-a", infrav1alpha1.TierMedium)
	if !quotas.ResourceQuotaSpecEqual(rq.Spec, want.Spec) {
		t.Errorf("resourcequota spec = %+v, want %+v", rq.Spec, want.Spec)
	}

	var lr corev1.LimitRange
	if err := r.Get(ctx, client.ObjectKey{Name: quotas.LimitRangeName, Namespace: "team-a"}, &lr); err != nil {
		t.Fatalf("expected limitrange to be created: %v", err)
	}

	var updated infrav1alpha1.ServiceProject
	if err := r.Get(ctx, client.ObjectKey{Name: "team-a"}, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Status.Phase != "Ready" {
		t.Errorf("status.phase = %q, want Ready", updated.Status.Phase)
	}
	if updated.Status.NamespaceName != "team-a" {
		t.Errorf("status.namespaceName = %q, want team-a", updated.Status.NamespaceName)
	}
	if updated.Status.SpecHash == "" {
		t.Errorf("status.specHash should be populated")
	}
	found := false
	for _, c := range updated.Status.Conditions {
		if c.Type == infrav1alpha1.ConditionReady && c.Status == metav1.ConditionTrue {
			found = true
		}
	}
	if !found {
		t.Errorf("expected Ready=True condition, got %+v", updated.Status.Conditions)
	}
}

func TestReconcileDefaultsToSmallTier(t *testing.T) {
	sp := &infrav1alpha1.ServiceProject{ObjectMeta: metav1.ObjectMeta{Name: "no-tier"}}
	r, _ := newReconciler(t, sp)
	reconcile(t, r, "no-tier")
	reconcile(t, r, "no-tier")

	var rq corev1.ResourceQuota
	if err := r.Get(context.Background(), client.ObjectKey{Name: quotas.ResourceQuotaName, Namespace: "no-tier"}, &rq); err != nil {
		t.Fatalf("expected resourcequota: %v", err)
	}
	want := quotas.BuildResourceQuota("no-tier", infrav1alpha1.TierSmall)
	if !quotas.ResourceQuotaSpecEqual(rq.Spec, want.Spec) {
		t.Errorf("expected default (small) tier quota, got %+v", rq.Spec)
	}
}

func TestReconcileHelmSkipsUpgradeWhenSpecHashUnchanged(t *testing.T) {
	values, _ := json.Marshal(map[string]interface{}{"replicaCount": 2})
	sp := &infrav1alpha1.ServiceProject{
		ObjectMeta: metav1.ObjectMeta{Name: "with-helm"},
		Spec: infrav1alpha1.ServiceProjectSpec{
			Tier: infrav1alpha1.TierSmall,
			Helm: &infrav1alpha1.HelmSpec{
				Chart:  "../deploy/charts/sample",
				Values: &runtime.RawExtension{Raw: values},
			},
		},
	}
	r, fh := newReconciler(t, sp)

	reconcile(t, r, "with-helm") // add finalizer
	reconcile(t, r, "with-helm") // provision + first install

	if fh.installs != 1 || fh.upgrades != 0 {
		t.Fatalf("after first provisioning reconcile: installs=%d upgrades=%d, want installs=1 upgrades=0", fh.installs, fh.upgrades)
	}

	// Reconciling again with an unchanged spec must not call EnsureRelease again.
	reconcile(t, r, "with-helm")
	if fh.installs != 1 || fh.upgrades != 0 {
		t.Fatalf("after no-op reconcile: installs=%d upgrades=%d, want installs=1 upgrades=0 (hash-gated)", fh.installs, fh.upgrades)
	}

	// Changing the spec must trigger an upgrade.
	var updated infrav1alpha1.ServiceProject
	if err := r.Get(context.Background(), client.ObjectKey{Name: "with-helm"}, &updated); err != nil {
		t.Fatal(err)
	}
	newValues, _ := json.Marshal(map[string]interface{}{"replicaCount": 3})
	updated.Spec.Helm.Values = &runtime.RawExtension{Raw: newValues}
	if err := r.Update(context.Background(), &updated); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r, "with-helm")
	if fh.upgrades != 1 {
		t.Fatalf("after spec change: upgrades=%d, want 1", fh.upgrades)
	}
}

func TestReconcileDeleteTearsDownInOrder(t *testing.T) {
	now := metav1.Now()
	sp := &infrav1alpha1.ServiceProject{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "doomed",
			Finalizers:        []string{infrav1alpha1.Finalizer},
			DeletionTimestamp: &now,
		},
		Spec: infrav1alpha1.ServiceProjectSpec{
			Tier: infrav1alpha1.TierSmall,
			Helm: &infrav1alpha1.HelmSpec{Chart: "../deploy/charts/sample"},
		},
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "doomed"}}
	rq := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: quotas.ResourceQuotaName, Namespace: "doomed"}}
	lr := &corev1.LimitRange{ObjectMeta: metav1.ObjectMeta{Name: quotas.LimitRangeName, Namespace: "doomed"}}

	r, fh := newReconciler(t, sp, ns, rq, lr)
	fh.installed["doomed"] = true

	reconcile(t, r, "doomed")

	if fh.uninstalls != 1 {
		t.Errorf("uninstalls = %d, want 1", fh.uninstalls)
	}

	ctx := context.Background()
	if err := r.Get(ctx, client.ObjectKey{Name: quotas.ResourceQuotaName, Namespace: "doomed"}, &corev1.ResourceQuota{}); !apierrors.IsNotFound(err) {
		t.Errorf("expected resourcequota to be deleted, got err=%v", err)
	}
	if err := r.Get(ctx, client.ObjectKey{Name: quotas.LimitRangeName, Namespace: "doomed"}, &corev1.LimitRange{}); !apierrors.IsNotFound(err) {
		t.Errorf("expected limitrange to be deleted, got err=%v", err)
	}
	if err := r.Get(ctx, client.ObjectKey{Name: "doomed"}, &corev1.Namespace{}); !apierrors.IsNotFound(err) {
		t.Errorf("expected namespace to be deleted, got err=%v", err)
	}

	// Once the last finalizer is removed from an object that already has a
	// DeletionTimestamp, the (fake, like the real) apiserver deletes it.
	var after infrav1alpha1.ServiceProject
	err := r.Get(ctx, client.ObjectKey{Name: "doomed"}, &after)
	if !apierrors.IsNotFound(err) {
		t.Errorf("expected ServiceProject to be gone after finalizer removal, got err=%v", err)
	}
}

func TestReconcileInvalidTierDoesNotProvision(t *testing.T) {
	sp := &infrav1alpha1.ServiceProject{
		ObjectMeta: metav1.ObjectMeta{Name: "bad-tier"},
		Spec:       infrav1alpha1.ServiceProjectSpec{Tier: "xl"},
	}
	r, _ := newReconciler(t, sp)
	reconcile(t, r, "bad-tier") // add finalizer
	reconcile(t, r, "bad-tier") // hits validation error

	ctx := context.Background()
	if err := r.Get(ctx, client.ObjectKey{Name: "bad-tier"}, &corev1.Namespace{}); !apierrors.IsNotFound(err) {
		t.Errorf("namespace should not be provisioned for an invalid tier, got err=%v", err)
	}

	var sp2 infrav1alpha1.ServiceProject
	if err := r.Get(ctx, client.ObjectKey{Name: "bad-tier"}, &sp2); err != nil {
		t.Fatal(err)
	}
	foundFalse := false
	for _, c := range sp2.Status.Conditions {
		if c.Type == infrav1alpha1.ConditionReady && c.Status == metav1.ConditionFalse && c.Reason == "InvalidTier" {
			foundFalse = true
		}
	}
	if !foundFalse {
		t.Errorf("expected Ready=False/InvalidTier condition, got %+v", sp2.Status.Conditions)
	}
}

func TestHelmValuesDecoding(t *testing.T) {
	raw, _ := json.Marshal(map[string]interface{}{"image": map[string]interface{}{"tag": "v1"}})
	v, err := helmValues(&infrav1alpha1.HelmSpec{Values: &runtime.RawExtension{Raw: raw}})
	if err != nil {
		t.Fatal(err)
	}
	img, ok := v["image"].(map[string]interface{})
	if !ok || img["tag"] != "v1" {
		t.Errorf("helmValues() = %+v, want image.tag=v1", v)
	}

	v, err = helmValues(nil)
	if err != nil || len(v) != 0 {
		t.Errorf("helmValues(nil) = %v, %v, want empty map, nil error", v, err)
	}
}

func TestHashSpecIsStableAndSensitiveToChanges(t *testing.T) {
	a := &infrav1alpha1.ServiceProjectSpec{Tier: infrav1alpha1.TierSmall}
	b := &infrav1alpha1.ServiceProjectSpec{Tier: infrav1alpha1.TierSmall}
	ha, err := hashSpec(a)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := hashSpec(b)
	if err != nil {
		t.Fatal(err)
	}
	if ha != hb {
		t.Errorf("hashSpec should be deterministic for identical specs")
	}

	c := &infrav1alpha1.ServiceProjectSpec{Tier: infrav1alpha1.TierLarge}
	hc, err := hashSpec(c)
	if err != nil {
		t.Fatal(err)
	}
	if ha == hc {
		t.Errorf("hashSpec should differ for different tiers")
	}
}
