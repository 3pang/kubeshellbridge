package audit

import "testing"

func TestCommandNamespace(t *testing.T) {
	cases := []struct {
		name     string
		current  string
		command  string
		recorded string
		next     string
	}{
		{"plain", "default", "kubectl get pods", "default", "default"},
		{"short flag", "default", "kubectl get pods -n kube-system", "kube-system", "default"},
		{"flag before verb", "default", "kubectl -n kube-system get pods", "kube-system", "default"},
		{"long flag", "default", "kubectl get pods --namespace=ops", "ops", "default"},
		{"long flag split", "apps", "helm upgrade rel ./chart --namespace payments", "payments", "apps"},
		{"all namespaces", "default", "kubectl get pods -A", "*", "default"},
		{"all long", "default", "kubectl get ns --all-namespaces", "*", "default"},
		{"explicit wins over all", "default", "kubectl get pods -A -n foo", "foo", "default"},
		{"stop at double dash", "default", "kubectl exec pod -- echo -n bar", "default", "default"},
		{"ns before double dash", "default", "kubectl exec -n foo pod -- echo -n bar", "foo", "default"},
		{"attached short flag", "default", "kubectl -nkube-system get pods", "kube-system", "default"},
		{"quoted ns", "default", `kubectl get pods -n "kube-system"`, "kube-system", "default"},
		{"set current context", "default", "kubectl config set-context --current --namespace=observability", "observability", "observability"},
		{"set other context", "default", "kubectl config set-context other --namespace=observability", "observability", "default"},
		{"full path", "default", "/usr/local/bin/kubectl get pods -n edge", "edge", "default"},
		{"not kubectl", "default", "echo -n hello", "default", "default"},
		{"empty current", "", "helm list", "default", "default"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, next := CommandNamespace(tc.current, tc.command)
			if got != tc.recorded || next != tc.next {
				t.Fatalf("CommandNamespace(%q, %q) = (%q, %q), want (%q, %q)", tc.current, tc.command, got, next, tc.recorded, tc.next)
			}
		})
	}
}
