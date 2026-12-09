package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kubeshellgate/internal/config"
	"kubeshellgate/internal/store"
	"kubeshellgate/internal/terminal"
)

func TestLoginAuditAndStatic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "data"))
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
	if err := st.AppendOutput(ctx, sid, &cid, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	code := 0
	if err := st.CloseCommand(ctx, cid, "kubectl get ns", "default", &code); err != nil {
		t.Fatal(err)
	}

	app := New(config.Config{
		DataDir:     dir,
		ClusterName: "dev",
		IdleTimeout: time.Minute,
		MaxLifetime: time.Hour,
		LoginTTL:    time.Hour,
		ShellRC:     filepath.Join(dir, "missing.bash"),
	}, st)
	h := app.Handler()

	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Body.String() != "ok" {
		t.Fatalf("health %d %s", health.Code, health.Body.String())
	}

	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/me", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("me without cookie: %d", unauth.Code)
	}

	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, jsonReq(http.MethodPost, "/api/login", `{"username":"admin","password":"nope"}`))
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad login %d %s", bad.Code, bad.Body.String())
	}

	login := httptest.NewRecorder()
	h.ServeHTTP(login, jsonReq(http.MethodPost, "/api/login", `{"username":"admin","password":"secret-pass"}`))
	if login.Code != http.StatusOK {
		t.Fatalf("login %d %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ksg_session" || !cookies[0].HttpOnly {
		t.Fatalf("cookie %+v", cookies)
	}

	me := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.AddCookie(cookies[0])
	h.ServeHTTP(me, req)
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"cluster":"dev"`) {
		t.Fatalf("me %d %s", me.Code, me.Body.String())
	}

	list := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/audit/commands?q=get", nil)
	req.AddCookie(cookies[0])
	h.ServeHTTP(list, req)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "kubectl get ns") {
		t.Fatalf("list %d %s", list.Code, list.Body.String())
	}

	out := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/audit/commands/1/output", nil)
	req.AddCookie(cookies[0])
	h.ServeHTTP(out, req)
	if out.Body.String() != "hello\n" {
		t.Fatalf("output %q header %v", out.Body.String(), out.Header().Get("X-Output-Truncated"))
	}

	if !terminal.Supported() {
		term := httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/api/terminal", nil)
		req.AddCookie(cookies[0])
		h.ServeHTTP(term, req)
		if term.Code != http.StatusNotImplemented {
			t.Fatalf("terminal %d %s", term.Code, term.Body.String())
		}
	}

	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	body, _ := io.ReadAll(page.Result().Body)
	if !bytes.Contains(body, []byte("KubeShellGate")) {
		t.Fatalf("index missing title: %s", body)
	}
}

func jsonReq(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}
