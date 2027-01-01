package kstore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// NewFake returns a started store backed by fake clients (tests only).
func NewFake(t testing.TB) *Store {
	t.Helper()
	listKinds := map[schema.GroupVersionResource]string{}
	for _, k := range allKinds {
		listKinds[k.GVR()] = k.Kind + "List"
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	// the real API server assigns UIDs and creation times; the fake does not
	dyn.PrependReactor("create", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if u, ok := a.(k8stesting.CreateAction).GetObject().(*unstructured.Unstructured); ok && u.GetUID() == "" {
			u.SetUID(types.UID(uuid.NewString()))
			u.SetCreationTimestamp(metav1.Now())
		}
		return false, nil, nil
	})
	st := NewWithClients(dyn, kubefake.NewSimpleClientset(), "k8s-editor")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := st.Start(ctx, false); err != nil {
		t.Fatal(err)
	}
	return st
}
