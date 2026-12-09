package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestBootstrapAndAuditRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	created, err := st.BootstrapAdmin(ctx, "admin", "secret-pass")
	if err != nil || !created {
		t.Fatalf("bootstrap: created=%v err=%v", created, err)
	}
	again, err := st.BootstrapAdmin(ctx, "other", "another-pass")
	if err != nil || again {
		t.Fatalf("second bootstrap should no-op: created=%v err=%v", again, err)
	}

	u, hash, err := st.UserForLogin(ctx, "admin")
	if err != nil || u.Username != "admin" || hash == "" || hash == "secret-pass" {
		t.Fatalf("user hash not stored: %+v %q err=%v", u, hash, err)
	}

	sid, err := st.CreateSession(ctx, u.ID, u.Username, "prod", "default")
	if err != nil {
		t.Fatal(err)
	}
	cid, err := st.OpenCommand(ctx, sid, u.ID, u.Username, "prod", "default")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateCommandText(ctx, cid, "kubectl get pods -n kube-system", "kube-system"); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendOutput(ctx, sid, &cid, []byte("pod-a\n")); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendOutput(ctx, sid, nil, []byte("prompt$ ")); err != nil {
		t.Fatal(err)
	}
	code := 0
	if err := st.CloseCommand(ctx, cid, "kubectl get pods -n kube-system", "kube-system", &code); err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, sid, "client_disconnect"); err != nil {
		t.Fatal(err)
	}

	list, more, err := st.ListCommands(ctx, CommandFilter{Username: "admin", Namespace: "kube-system", Query: "get pods"})
	if err != nil || more || len(list) != 1 {
		t.Fatalf("list=%+v more=%v err=%v", list, more, err)
	}
	if list[0].ExitCode == nil || *list[0].ExitCode != 0 || list[0].Cluster != "prod" {
		t.Fatalf("command record: %+v", list[0])
	}
	var buf capture
	n, err := st.WriteOutput(ctx, &cid, "", 0, &buf)
	if err != nil || n != int64(len("pod-a\n")) || buf.String() != "pod-a\n" {
		t.Fatalf("output n=%d buf=%q err=%v", n, buf.String(), err)
	}
	buf.Reset()
	_, err = st.WriteOutput(ctx, nil, sid, 0, &buf)
	if err != nil || buf.String() != "pod-a\nprompt$ " {
		t.Fatalf("session output %q err=%v", buf.String(), err)
	}
}

func TestLikeUnderscoreIsLiteral(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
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
	sid, err := st.CreateSession(ctx, u.ID, u.Username, "dev", "default")
	if err != nil {
		t.Fatal(err)
	}
	cid, err := st.OpenCommand(ctx, sid, u.ID, u.Username, "dev", "default")
	if err != nil {
		t.Fatal(err)
	}
	code := 0
	if err := st.CloseCommand(ctx, cid, "echo a_b", "default", &code); err != nil {
		t.Fatal(err)
	}
	list, _, err := st.ListCommands(ctx, CommandFilter{Query: "a_b"})
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	list, _, err = st.ListCommands(ctx, CommandFilter{Query: "aXb"})
	if err != nil || len(list) != 0 {
		t.Fatalf("underscore should not be a wildcard: %+v err=%v", list, err)
	}
}

type capture struct{ b []byte }

func (c *capture) Write(p []byte) (int, error) {
	c.b = append(c.b, p...)
	return len(p), nil
}
func (c *capture) String() string { return string(c.b) }
func (c *capture) Reset()         { c.b = nil }
