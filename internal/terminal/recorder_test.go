package terminal

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"

	"kubeshellgate/internal/store"
)

func TestRecorderAuditsCommand(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.BootstrapAdmin(ctx, "admin", "secret-pass"); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.UserForLogin(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	sid, err := st.CreateSession(ctx, u.ID, u.Username, "prod", "default")
	if err != nil {
		t.Fatal(err)
	}
	rec := &Recorder{
		Store: st, SessionID: sid, UserID: u.ID, Username: u.Username,
		Cluster: "prod", Namespace: "default",
	}
	cmd := "kubectl get pods -n kube-system"
	b64 := base64.StdEncoding.EncodeToString([]byte(cmd))
	p := NewParser()
	var client []byte
	for _, chunk := range []string{
		"admin@prod:~$ ",
		"\033]7633;C\a",
		"\033]7633;T;" + b64 + "\a",
		"pod-a   1/1   Running\r\n",
		"\033]7633;D;0;" + b64 + "\a",
		"admin@prod:~$ ",
	} {
		out, err := rec.Apply(ctx, p.Push([]byte(chunk)))
		if err != nil {
			t.Fatal(err)
		}
		client = append(client, out...)
	}
	if string(client) != "admin@prod:~$ pod-a   1/1   Running\r\nadmin@prod:~$ " {
		t.Fatalf("client %q", client)
	}
	list, _, err := st.ListCommands(ctx, store.CommandFilter{})
	if err != nil || len(list) != 1 {
		t.Fatalf("list %+v err %v", list, err)
	}
	got := list[0]
	if got.Command != cmd || got.Namespace != "kube-system" || got.Username != "admin" || got.Cluster != "prod" {
		t.Fatalf("record %+v", got)
	}
	if got.ExitCode == nil || *got.ExitCode != 0 || got.EndedAt == nil {
		t.Fatalf("exit %+v", got)
	}
	if rec.Namespace != "default" {
		t.Fatalf("context namespace should stay default, got %s", rec.Namespace)
	}

	setCmd := "kubectl config set-context --current --namespace=observability"
	setB64 := base64.StdEncoding.EncodeToString([]byte(setCmd))
	chunks := []string{
		"\033]7633;C\a",
		"\033]7633;T;" + setB64 + "\a",
		"Context modified.\r\n",
		"\033]7633;D;0;" + setB64 + "\a",
	}
	for _, chunk := range chunks {
		if _, err := rec.Apply(ctx, p.Push([]byte(chunk))); err != nil {
			t.Fatal(err)
		}
	}
	if rec.Namespace != "observability" {
		t.Fatalf("namespace after set-context: %s", rec.Namespace)
	}
}

func TestRecorderKeepsNamespaceWhenCommandFails(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.BootstrapAdmin(ctx, "admin", "secret-pass"); err != nil {
		t.Fatal(err)
	}
	u, _, err := st.UserForLogin(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	sid, err := st.CreateSession(ctx, u.ID, "admin", "prod", "default")
	if err != nil {
		t.Fatal(err)
	}
	rec := &Recorder{Store: st, SessionID: sid, UserID: u.ID, Username: "admin", Cluster: "prod", Namespace: "default"}
	cmd := "kubectl config set-context --current --namespace=observability"
	b64 := base64.StdEncoding.EncodeToString([]byte(cmd))
	p := NewParser()
	stream := "\033]7633;C\a\033]7633;D;1;" + b64 + "\a"
	if _, err := rec.Apply(ctx, p.Push([]byte(stream))); err != nil {
		t.Fatal(err)
	}
	if rec.Namespace != "default" {
		t.Fatalf("failed set-context changed namespace to %s", rec.Namespace)
	}
	list, _, err := st.ListCommands(ctx, store.CommandFilter{})
	if err != nil || len(list) != 1 || list[0].ExitCode == nil || *list[0].ExitCode != 1 {
		t.Fatalf("list %+v err %v", list, err)
	}
	if list[0].Namespace != "observability" || list[0].Command != cmd {
		t.Fatalf("recorded %+v", list[0])
	}
}
