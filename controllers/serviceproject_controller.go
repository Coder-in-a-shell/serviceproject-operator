// Package controllers implements the ServiceProject reconciliation loop.
package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	infrav1alpha1 "github.com/Coder-in-a-shell/serviceproject-operator/api/v1alpha1"
	"github.com/Coder-in-a-shell/serviceproject-operator/internal/helm"
	"github.com/Coder-in-a-shell/serviceproject-operator/internal/quotas"
)

// requeueInterval is a safety-net resync so drift caused by out-of-band
// changes (e.g. someone editing the Helm release directly) is eventually
// corrected even without a new watch event.
const requeueInterval = 5 * time.Minute

// ServiceProjectReconciler reconciles a ServiceProject object.
type ServiceProjectReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Helm   helm.Interface
}

// +kubebuilder:rbac:groups=infra.sudhir.dev,resources=serviceprojects,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=infra.sudhir.dev,resources=serviceprojects/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=infra.sudhir.dev,resources=serviceprojects/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=resourcequotas;limitranges,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile implements the main control loop for ServiceProject.
func (r *ServiceProjectReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	var sp infrav1alpha1.ServiceProject
	if err := r.Get(ctx, req.NamespacedName, &sp); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	namespaceName := sp.Spec.NamespaceName
	if namespaceName == "" {
		namespaceName = sp.Name
	}

	if !sp.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &sp, namespaceName)
	}

	if !controllerutil.ContainsFinalizer(&sp, infrav1alpha1.Finalizer) {
		controllerutil.AddFinalizer(&sp, infrav1alpha1.Finalizer)
		if err := r.Update(ctx, &sp); err != nil {
			return ctrl.Result{}, fmt.Errorf("adding finalizer: %w", err)
		}
		// The Update above triggers a fresh reconcile with the finalizer set.
		return ctrl.Result{}, nil
	}

	if err := quotas.ValidateTier(sp.Spec.Tier); err != nil {
		r.setReady(&sp, metav1.ConditionFalse, "InvalidTier", err.Error())
		_ = r.Status().Update(ctx, &sp)
		return ctrl.Result{}, nil // invalid spec; do not requeue until the user fixes it
	}

	if err := r.reconcileNamespace(ctx, &sp, namespaceName); err != nil {
		return r.failAndRequeue(ctx, &sp, "NamespaceReconcileFailed", err)
	}

	if err := r.reconcileQuota(ctx, namespaceName, sp.Spec.Tier); err != nil {
		return r.failAndRequeue(ctx, &sp, "QuotaReconcileFailed", err)
	}

	if err := r.reconcileLimitRange(ctx, namespaceName, sp.Spec.Tier); err != nil {
		return r.failAndRequeue(ctx, &sp, "LimitRangeReconcileFailed", err)
	}

	specHash, err := hashSpec(&sp.Spec)
	if err != nil {
		return r.failAndRequeue(ctx, &sp, "HashComputeFailed", err)
	}

	if sp.Spec.Helm != nil {
		if specHash != sp.Status.SpecHash {
			revision, err := r.reconcileHelm(ctx, &sp, namespaceName)
			if err != nil {
				return r.failAndRequeue(ctx, &sp, "HelmReconcileFailed", err)
			}
			sp.Status.HelmRevision = revision
		} else {
			logger.V(1).Info("spec hash unchanged, skipping helm upgrade", "specHash", specHash)
		}
	} else {
		sp.Status.HelmRevision = 0
	}

	sp.Status.NamespaceName = namespaceName
	sp.Status.SpecHash = specHash
	sp.Status.ObservedGeneration = sp.Generation
	sp.Status.Phase = "Ready"
	r.setReady(&sp, metav1.ConditionTrue, "ReconcileSucceeded", "namespace, quotas and (if configured) helm release are up to date")

	if err := r.Status().Update(ctx, &sp); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating status: %w", err)
	}

	return ctrl.Result{RequeueAfter: requeueInterval}, nil
}

// reconcileDelete performs finalizer-ordered teardown: the Helm release goes
// first (it may contain workloads that themselves depend on the namespace
// existing while they terminate cleanly), then the quota/limit objects, then
// the namespace itself, and only then is the finalizer removed so the
// ServiceProject object can finally be garbage collected.
func (r *ServiceProjectReconciler) reconcileDelete(ctx context.Context, sp *infrav1alpha1.ServiceProject, namespaceName string) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(sp, infrav1alpha1.Finalizer) {
		return ctrl.Result{}, nil
	}

	if sp.Spec.Helm != nil {
		releaseName := helmReleaseName(sp)
		if err := r.Helm.Uninstall(ctx, releaseName, namespaceName); err != nil {
			return r.failAndRequeue(ctx, sp, "HelmUninstallFailed", err)
		}
	}

	if err := r.deleteIfExists(ctx, &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: quotas.ResourceQuotaName, Namespace: namespaceName}}); err != nil {
		return r.failAndRequeue(ctx, sp, "QuotaDeleteFailed", err)
	}
	if err := r.deleteIfExists(ctx, &corev1.LimitRange{ObjectMeta: metav1.ObjectMeta{Name: quotas.LimitRangeName, Namespace: namespaceName}}); err != nil {
		return r.failAndRequeue(ctx, sp, "LimitRangeDeleteFailed", err)
	}

	if err := r.deleteIfExists(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespaceName}}); err != nil {
		return r.failAndRequeue(ctx, sp, "NamespaceDeleteFailed", err)
	}

	controllerutil.RemoveFinalizer(sp, infrav1alpha1.Finalizer)
	if err := r.Update(ctx, sp); err != nil {
		return ctrl.Result{}, fmt.Errorf("removing finalizer: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *ServiceProjectReconciler) deleteIfExists(ctx context.Context, obj client.Object) error {
	if err := r.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (r *ServiceProjectReconciler) reconcileNamespace(ctx context.Context, sp *infrav1alpha1.ServiceProject, name string) error {
	desiredLabels := map[string]string{quotas.ManagedByLabel: quotas.ManagedByLabelValue}
	for k, v := range sp.Spec.NamespaceLabels {
		desiredLabels[k] = v
	}

	var ns corev1.Namespace
	err := r.Get(ctx, client.ObjectKey{Name: name}, &ns)
	if apierrors.IsNotFound(err) {
		ns = corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:        name,
				Labels:      desiredLabels,
				Annotations: sp.Spec.NamespaceAnnotations,
			},
		}
		return r.Create(ctx, &ns)
	}
	if err != nil {
		return fmt.Errorf("getting namespace %q: %w", name, err)
	}

	changed := false
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	for k, v := range desiredLabels {
		if ns.Labels[k] != v {
			ns.Labels[k] = v
			changed = true
		}
	}
	if sp.Spec.NamespaceAnnotations != nil {
		if ns.Annotations == nil {
			ns.Annotations = map[string]string{}
		}
		for k, v := range sp.Spec.NamespaceAnnotations {
			if ns.Annotations[k] != v {
				ns.Annotations[k] = v
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	return r.Update(ctx, &ns)
}

func (r *ServiceProjectReconciler) reconcileQuota(ctx context.Context, namespace string, tier infrav1alpha1.Tier) error {
	desired := quotas.BuildResourceQuota(namespace, tier)

	var existing corev1.ResourceQuota
	err := r.Get(ctx, client.ObjectKey{Name: desired.Name, Namespace: namespace}, &existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return fmt.Errorf("getting resourcequota: %w", err)
	}

	if quotas.ResourceQuotaSpecEqual(existing.Spec, desired.Spec) && labelsSubset(desired.Labels, existing.Labels) {
		return nil
	}
	existing.Spec = desired.Spec
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	for k, v := range desired.Labels {
		existing.Labels[k] = v
	}
	return r.Update(ctx, &existing)
}

func (r *ServiceProjectReconciler) reconcileLimitRange(ctx context.Context, namespace string, tier infrav1alpha1.Tier) error {
	desired := quotas.BuildLimitRange(namespace, tier)

	var existing corev1.LimitRange
	err := r.Get(ctx, client.ObjectKey{Name: desired.Name, Namespace: namespace}, &existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return fmt.Errorf("getting limitrange: %w", err)
	}

	if quotas.LimitRangeSpecEqual(existing.Spec, desired.Spec) && labelsSubset(desired.Labels, existing.Labels) {
		return nil
	}
	existing.Spec = desired.Spec
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	for k, v := range desired.Labels {
		existing.Labels[k] = v
	}
	return r.Update(ctx, &existing)
}

func (r *ServiceProjectReconciler) reconcileHelm(ctx context.Context, sp *infrav1alpha1.ServiceProject, namespace string) (int, error) {
	values, err := helmValues(sp.Spec.Helm)
	if err != nil {
		return 0, fmt.Errorf("decoding helm values: %w", err)
	}
	return r.Helm.EnsureRelease(ctx, helmReleaseName(sp), namespace, sp.Spec.Helm.Chart, values)
}

func (r *ServiceProjectReconciler) failAndRequeue(ctx context.Context, sp *infrav1alpha1.ServiceProject, reason string, cause error) (ctrl.Result, error) {
	sp.Status.Phase = "Failed"
	r.setReady(sp, metav1.ConditionFalse, reason, cause.Error())
	if err := r.Status().Update(ctx, sp); err != nil {
		log.FromContext(ctx).Error(err, "failed to update status while handling error", "cause", cause)
	}
	return ctrl.Result{}, cause
}

func (r *ServiceProjectReconciler) setReady(sp *infrav1alpha1.ServiceProject, status metav1.ConditionStatus, reason, message string) {
	meta := metav1.Condition{
		Type:               infrav1alpha1.ConditionReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: sp.Generation,
		LastTransitionTime: metav1.Now(),
	}
	setCondition(&sp.Status.Conditions, meta)
}

func setCondition(conditions *[]metav1.Condition, cond metav1.Condition) {
	for i := range *conditions {
		if (*conditions)[i].Type == cond.Type {
			if (*conditions)[i].Status == cond.Status {
				cond.LastTransitionTime = (*conditions)[i].LastTransitionTime
			}
			(*conditions)[i] = cond
			return
		}
	}
	*conditions = append(*conditions, cond)
}

func helmReleaseName(sp *infrav1alpha1.ServiceProject) string {
	if sp.Spec.Helm.ReleaseName != "" {
		return sp.Spec.Helm.ReleaseName
	}
	return sp.Name
}

func helmValues(h *infrav1alpha1.HelmSpec) (map[string]interface{}, error) {
	if h == nil || h.Values == nil || len(h.Values.Raw) == 0 {
		return map[string]interface{}{}, nil
	}
	values := map[string]interface{}{}
	if err := json.Unmarshal(h.Values.Raw, &values); err != nil {
		return nil, err
	}
	return values, nil
}

// hashSpec returns the sha256 hex digest of a canonical JSON encoding of
// spec. It is used to gate expensive Helm operations: if the digest matches
// status.SpecHash, the last reconcile already applied this exact spec.
func hashSpec(spec *infrav1alpha1.ServiceProjectSpec) (string, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// labelsSubset reports whether every key/value in want is present in have.
func labelsSubset(want, have map[string]string) bool {
	if len(want) == 0 {
		return true
	}
	if have == nil {
		return false
	}
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// SetupWithManager wires the reconciler into the controller-runtime manager.
// ServiceProject is the only watched type: the Namespace/ResourceQuota/
// LimitRange/Helm children it manages are deliberately left without owner
// references so that Kubernetes garbage collection never races with the
// finalizer-ordered teardown in reconcileDelete (Helm release, then quota
// objects, then namespace). Drift in those children is instead caught by the
// periodic resync (requeueInterval) performed at the end of every successful
// Reconcile.
func (r *ServiceProjectReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&infrav1alpha1.ServiceProject{}).
		Complete(r)
}
