package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Tier selects the ResourceQuota/LimitRange sizing profile applied to the
// provisioned namespace. See internal/quotas for the concrete values.
type Tier string

const (
	// TierSmall provisions 2 CPU / 4Gi memory.
	TierSmall Tier = "small"
	// TierMedium provisions 4 CPU / 8Gi memory.
	TierMedium Tier = "medium"
	// TierLarge provisions 8 CPU / 16Gi memory.
	TierLarge Tier = "large"
)

// Finalizer is attached to every ServiceProject so the controller can run
// ordered teardown of the resources it owns before the object is removed.
const Finalizer = "infra.sudhir.dev/finalizer"

// HelmSpec configures an optional Helm release deployed into the namespace
// provisioned for a ServiceProject.
type HelmSpec struct {
	// Chart is the chart reference to install. It may be a local filesystem
	// path (e.g. "deploy/charts/sample") or a chart name resolved against
	// Repo (e.g. "bitnami/nginx").
	Chart string `json:"chart"`

	// Repo is the Helm chart repository URL used to resolve Chart when it is
	// not a local path. Optional.
	// +optional
	Repo string `json:"repo,omitempty"`

	// Version is the chart version to install/upgrade. Optional; defaults to
	// the latest version available.
	// +optional
	Version string `json:"version,omitempty"`

	// ReleaseName overrides the Helm release name. Defaults to the
	// ServiceProject's name.
	// +optional
	ReleaseName string `json:"releaseName,omitempty"`

	// Values holds freeform Helm values equivalent to a values.yaml file,
	// merged over the chart's defaults.
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	Values *runtime.RawExtension `json:"values,omitempty"`
}

// ServiceProjectSpec defines the desired state of a ServiceProject.
type ServiceProjectSpec struct {
	// Tier selects the ResourceQuota/LimitRange sizing profile for the
	// provisioned namespace.
	// +kubebuilder:validation:Enum=small;medium;large
	// +kubebuilder:default=small
	// +optional
	Tier Tier `json:"tier,omitempty"`

	// NamespaceName overrides the name of the namespace that is provisioned.
	// Defaults to the ServiceProject's own name.
	// +optional
	NamespaceName string `json:"namespaceName,omitempty"`

	// NamespaceLabels are extra labels merged onto the provisioned Namespace.
	// +optional
	NamespaceLabels map[string]string `json:"namespaceLabels,omitempty"`

	// NamespaceAnnotations are extra annotations merged onto the provisioned
	// Namespace.
	// +optional
	NamespaceAnnotations map[string]string `json:"namespaceAnnotations,omitempty"`

	// Helm, when set, installs and keeps in sync a Helm release inside the
	// provisioned namespace.
	// +optional
	Helm *HelmSpec `json:"helm,omitempty"`
}

// ServiceProjectStatus reflects the observed state of a ServiceProject.
type ServiceProjectStatus struct {
	// Phase is a short human-readable summary of the current reconciliation
	// state (e.g. Provisioning, Ready, Terminating, Failed).
	// +optional
	Phase string `json:"phase,omitempty"`

	// ObservedGeneration is the most recent generation observed by the
	// controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// SpecHash is the sha256 hex digest of the last successfully reconciled
	// spec. It is used to skip expensive operations, such as Helm upgrades,
	// when nothing meaningful has changed.
	// +optional
	SpecHash string `json:"specHash,omitempty"`

	// NamespaceName is the namespace actually provisioned for this
	// ServiceProject.
	// +optional
	NamespaceName string `json:"namespaceName,omitempty"`

	// HelmRevision is the release revision number of the last successfully
	// applied Helm release, if any.
	// +optional
	HelmRevision int `json:"helmRevision,omitempty"`

	// Conditions represent the latest available observations of the
	// ServiceProject's state.
	// +optional
	// +patchMergeKey=type
	// +patchStrategy=merge
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// Condition types managed by the controller.
const (
	ConditionReady = "Ready"
)

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=sp
// +kubebuilder:printcolumn:name="Tier",type=string,JSONPath=`.spec.tier`
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespaceName`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ServiceProject is the Schema for the serviceprojects API. It is
// cluster-scoped: reconciling one provisions a Namespace, tiered
// ResourceQuota/LimitRange objects, and an optional Helm release.
type ServiceProject struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ServiceProjectSpec   `json:"spec,omitempty"`
	Status ServiceProjectStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ServiceProjectList contains a list of ServiceProject.
type ServiceProjectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ServiceProject `json:"items"`
}
