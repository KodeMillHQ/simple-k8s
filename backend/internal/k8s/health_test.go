package k8s

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestHealthWithLimitedAccess(t *testing.T) {
	ctx := context.Background()
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}, Status: corev1.NodeStatus{
		Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}}
	fail := func(cs *fake.Clientset, resource string, err error) {
		cs.PrependReactor("list", resource, func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, err })
	}

	h, err := healthOf(ctx, fake.NewSimpleClientset(node), "c")
	if err != nil || h.NodeCount == nil || *h.NodeCount != 1 || *h.ReadyNodes != 1 || h.Namespaced == nil {
		t.Fatalf("full access: %+v, %v", h, err)
	}

	cs := fake.NewSimpleClientset(node)
	for _, r := range []string{"nodes", "namespaces"} {
		fail(cs, r, apierrors.NewForbidden(schema.GroupResource{Resource: r}, "", errors.New("no")))
	}
	h, err = healthOf(ctx, cs, "c")
	if err != nil || h.NodeCount != nil || h.ReadyNodes != nil || h.Namespaced != nil {
		t.Fatalf("limited access: %+v, %v", h, err)
	}

	cs = fake.NewSimpleClientset(node)
	fail(cs, "nodes", errors.New("connection refused"))
	if _, err = healthOf(ctx, cs, "c"); err == nil {
		t.Fatal("a cluster that does not answer was reported as healthy")
	}
}
