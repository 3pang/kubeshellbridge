package terminal

import (
	"strings"
	"testing"
)

func TestShellEnvStripsAdminSecret(t *testing.T) {
	env := ShellEnv([]string{
		"PATH=/usr/bin",
		"ADMIN_PASSWORD=super-secret",
		"ADMIN_USERNAME=admin",
		"KUBERNETES_SERVICE_HOST=10.0.0.1",
		"HOME=/root",
	}, "/data/home/admin", "prod")
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "super-secret") || strings.Contains(joined, "ADMIN_USERNAME") {
		t.Fatalf("admin credentials leaked: %s", joined)
	}
	if !strings.Contains(joined, "KUBERNETES_SERVICE_HOST=10.0.0.1") {
		t.Fatal("in-cluster env should be kept")
	}
	if !strings.Contains(joined, "HOME=/data/home/admin") || !strings.Contains(joined, "CLUSTER_NAME=prod") {
		t.Fatalf("replacements missing: %s", joined)
	}
}
