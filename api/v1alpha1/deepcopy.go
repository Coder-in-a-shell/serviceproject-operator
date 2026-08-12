package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// The DeepCopy methods below are hand-written (this project deliberately
// avoids the controller-gen scaffolding pipeline). They must be kept in sync
// with the field additions in types.go.

// DeepCopyInto copies the receiver into out.
func (in *HelmSpec) DeepCopyInto(out *HelmSpec) {
	*out = *in
	if in.Values != nil {
		out.Values = in.Values.DeepCopy()
	}
}

// DeepCopy returns a deep copy of the receiver.
func (in *HelmSpec) DeepCopy() *HelmSpec {
	if in == nil {
		return nil
	}
	out := new(HelmSpec)
	in.DeepCopyInto(out)
	return out
}

// DeepCopyInto copies the receiver into out.
func (in *ServiceProjectSpec) DeepCopyInto(out *ServiceProjectSpec) {
	*out = *in
	if in.NamespaceLabels != nil {
		out.NamespaceLabels = make(map[string]string, len(in.NamespaceLabels))
		for k, v := range in.NamespaceLabels {
			out.NamespaceLabels[k] = v
		}
	}
	if in.NamespaceAnnotations != nil {
		out.NamespaceAnnotations = make(map[string]string, len(in.NamespaceAnnotations))
		for k, v := range in.NamespaceAnnotations {
			out.NamespaceAnnotations[k] = v
		}
	}
	if in.Helm != nil {
		out.Helm = new(HelmSpec)
		in.Helm.DeepCopyInto(out.Helm)
	}
}

// DeepCopy returns a deep copy of the receiver.
func (in *ServiceProjectSpec) DeepCopy() *ServiceProjectSpec {
	if in == nil {
		return nil
	}
	out := new(ServiceProjectSpec)
	in.DeepCopyInto(out)
	return out
}

// DeepCopyInto copies the receiver into out.
func (in *ServiceProjectStatus) DeepCopyInto(out *ServiceProjectStatus) {
	*out = *in
	if in.Conditions != nil {
		out.Conditions = make([]metav1.Condition, len(in.Conditions))
		for i := range in.Conditions {
			in.Conditions[i].DeepCopyInto(&out.Conditions[i])
		}
	}
}

// DeepCopy returns a deep copy of the receiver.
func (in *ServiceProjectStatus) DeepCopy() *ServiceProjectStatus {
	if in == nil {
		return nil
	}
	out := new(ServiceProjectStatus)
	in.DeepCopyInto(out)
	return out
}

// DeepCopyInto copies the receiver into out.
func (in *ServiceProject) DeepCopyInto(out *ServiceProject) {
	*out = *in
	out.TypeMeta = in.TypeMeta
	in.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	in.Spec.DeepCopyInto(&out.Spec)
	in.Status.DeepCopyInto(&out.Status)
}

// DeepCopy returns a deep copy of the receiver.
func (in *ServiceProject) DeepCopy() *ServiceProject {
	if in == nil {
		return nil
	}
	out := new(ServiceProject)
	in.DeepCopyInto(out)
	return out
}

// DeepCopyObject implements runtime.Object.
func (in *ServiceProject) DeepCopyObject() runtime.Object {
	if c := in.DeepCopy(); c != nil {
		return c
	}
	return nil
}

// DeepCopyInto copies the receiver into out.
func (in *ServiceProjectList) DeepCopyInto(out *ServiceProjectList) {
	*out = *in
	out.TypeMeta = in.TypeMeta
	in.ListMeta.DeepCopyInto(&out.ListMeta)
	if in.Items != nil {
		out.Items = make([]ServiceProject, len(in.Items))
		for i := range in.Items {
			in.Items[i].DeepCopyInto(&out.Items[i])
		}
	}
}

// DeepCopy returns a deep copy of the receiver.
func (in *ServiceProjectList) DeepCopy() *ServiceProjectList {
	if in == nil {
		return nil
	}
	out := new(ServiceProjectList)
	in.DeepCopyInto(out)
	return out
}

// DeepCopyObject implements runtime.Object.
func (in *ServiceProjectList) DeepCopyObject() runtime.Object {
	if c := in.DeepCopy(); c != nil {
		return c
	}
	return nil
}
