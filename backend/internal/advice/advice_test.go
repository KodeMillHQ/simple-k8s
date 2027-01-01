package advice

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func parse(t *testing.T, text string) *unstructured.Unstructured {
	t.Helper()
	u := &unstructured.Unstructured{}
	if err := yaml.Unmarshal([]byte(text), &u.Object); err != nil {
		t.Fatal(err)
	}
	return u
}

const sloppy = `
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      hostNetwork: true
      containers:
        - {name: app, image: "registry:5000/web", securityContext: {privileged: true}}
`

const tidy = `
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: 2
  template:
    spec:
      containers:
        - name: app
          image: registry:5000/web:1.2
          ports: [{containerPort: 80}]
          resources: {requests: {cpu: 50m, memory: 64Mi}, limits: {memory: 128Mi}}
          readinessProbe: {httpGet: {path: /, port: 80}}
`

func TestCheck(t *testing.T) {
	got := Check(parse(t, sloppy), nil)
	if len(got) != len(Rules) {
		t.Fatalf("want every rule to fire, got %+v", got)
	}
	for _, a := range got {
		if a.Level != Warn || a.Fix == "" {
			t.Errorf("default must be a warning with a fix: %+v", a)
		}
	}
	if got := Check(parse(t, tidy), nil); len(got) != 0 {
		t.Errorf("clean manifest: %+v", got)
	}
	if got := Check(parse(t, "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: x}"), nil); len(got) != 0 {
		t.Errorf("no pod template: %+v", got)
	}
}

func TestLevels(t *testing.T) {
	got := Check(parse(t, sloppy), map[string]string{Privileged: Block, SingleReplica: Off})
	if len(got) != len(Rules)-1 {
		t.Fatalf("a rule set to off must be silent: %+v", got)
	}
	if a, ok := Blocked(got); !ok || a.Rule != Privileged {
		t.Errorf("blocked = %+v %v", a, ok)
	}
}

func TestFloatingTag(t *testing.T) {
	for image, want := range map[string]bool{
		"nginx": true, "nginx:latest": true, "host:5000/nginx": true, "nginx:1.27": false, "host:5000/a/nginx:1": false, "nginx@sha256:abc": false,
	} {
		if got := floatingTag(image); got != want {
			t.Errorf("%s: %v", image, got)
		}
	}
}
