package gitlab

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
)

// recorder 是假传输层：记下每个请求，按 status/body 回包。
type recorder struct {
	urls    []string
	headers []http.Header
	status  int
	body    string
	loc     string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.urls = append(r.urls, req.URL.String())
	r.headers = append(r.headers, req.Header.Clone())
	st := r.status
	if st == 0 {
		st = 200
	}
	h := http.Header{}
	if r.loc != "" {
		h.Set("Location", r.loc)
	}
	return &http.Response{StatusCode: st, Header: h, Body: io.NopCloser(strings.NewReader(r.body)), Request: req}, nil
}

var conf = config.GitLab{URL: "https://gitlab.example.com", Host: "gitlab.example.com", Token: "SECRETTOK"}

// 用例表（curl 形态那几条换成 net/http 等价物）。
func TestHostGuard(t *testing.T) {
	rec := &recorder{body: "[]"}
	c := NewWith(conf, rec, Options{})
	ctx := context.Background()
	// @positive-control: origin 在 github.com 时必须零请求 —— 这是本库存在的理由
	for _, remote := range []string{"https://github.com/a/b.git", "git@github.com:a/b.git", "https://gitlab.example.com.evil.test/a/b.git"} {
		if _, ok := c.ForRemote(remote); ok {
			t.Errorf("%s 不该算同主机", remote)
		}
	}
	if len(rec.urls) != 0 {
		t.Fatalf("origin=github.com 全程应零请求，得 %v", rec.urls)
	}
	sameHost(t, c, rec, ctx)
}

func sameHost(t *testing.T, c *Client, rec *recorder, ctx context.Context) {
	p1, ok1 := c.ForRemote("git@gitlab.example.com:team/app.git")
	p2, _ := c.ForRemote("ssh://git@gitlab.example.com:2222/team/app.git")
	r := c.GetJSON(ctx, "/projects/team%2Fapp/pipelines?sha=abc")
	if !r.OK || len(rec.urls) != 1 {
		t.Fatalf("同主机才发：%+v %v", r, rec.urls)
	}
	for name, ok := range map[string]bool{
		"同主机 scp → 项目路径":        ok1 && p1 == "team/app",
		"同主机 ssh:// 带端口 → 项目路径": p2 == "team/app",
		"发往 gitlab.url":         rec.urls[0] == "https://gitlab.example.com/api/v4/projects/team%2Fapp/pipelines?sha=abc",
		"token 只在请求头里":          rec.headers[0].Get("PRIVATE-TOKEN") == "SECRETTOK" && !strings.Contains(rec.urls[0], "SECRETTOK"),
		"换主机的 URL 被拒":           !c.Allowed("https://github.com/api/v4/x"),
		"换协议的 URL 被拒":           !c.Allowed("http://gitlab.example.com/api/v4/x"),
	} {
		if !ok {
			t.Error(name)
		}
	}
}

func TestNotConfigured(t *testing.T) {
	rec := &recorder{body: "[]"}
	ctx := context.Background()
	for name, cf := range map[string]config.GitLab{
		"没配 gitlab.url":          {Token: "x"},
		"没有 token":               {URL: "https://gitlab.example.com"},
		"gitlab.url 是 http → 不发": {URL: "http://gitlab.example.com", Token: "x"},
	} {
		c := NewWith(cf, rec, Options{})
		if c.Configured() {
			t.Errorf("%s：不该算接入", name)
		}
		if _, ok := c.ForRemote("https://gitlab.example.com/a/b"); ok || c.GetJSON(ctx, "/x").OK {
			t.Errorf("%s：不该发", name)
		}
	}
	if len(rec.urls) != 0 {
		t.Fatalf("未接入时零请求，得 %v", rec.urls)
	}
}

func TestNoRedirectAndRedact(t *testing.T) {
	rec := &recorder{status: 302, loc: "https://evil.example.org/steal"}
	c := NewWith(conf, rec, Options{})
	r := c.GetJSON(context.Background(), "/x")
	if r.OK || r.Status != 302 || len(rec.urls) != 1 {
		t.Fatalf("不跟随跳转：%+v %v", r, rec.urls)
	}
	g := &guard{base: c.base, next: rec}
	for _, u := range []string{"https://other.example.org/api/v4/x", "http://gitlab.example.com/api/v4/x"} {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		if _, err := g.RoundTrip(req); err == nil {
			t.Fatalf("guard 必须拒发非 gitlab.url 同源的请求：%s", u)
		}
	}
	if got := c.redact("boom SECRETTOK boom"); strings.Contains(got, "SECRETTOK") {
		t.Fatalf("报错文本必须脱敏：%s", got)
	}
}

func TestStatusAndJSON(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		status int
		body   string
		ok     bool
		err    string
	}{
		{200, `[{"a":1}]`, true, ""},
		{200, `not json`, false, "bad json"},
		{401, `{"message":"401 Unauthorized"}`, false, "HTTP 401"},
	}
	for _, tc := range cases {
		c := NewWith(conf, &recorder{status: tc.status, body: tc.body}, Options{})
		r := c.GetJSON(ctx, "/x")
		if r.OK != tc.ok || r.Err != tc.err {
			t.Errorf("status %d：得 %+v", tc.status, r)
		}
	}
	// 真 net/http 栈（httptest TLS）走一遍：POST 带 JSON 正文
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || string(b) != `{"a":1}` {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := NewWith(config.GitLab{URL: srv.URL, Token: "t"}, srv.Client().Transport, Options{})
	if r := c.Request(ctx, http.MethodPost, "/y", map[string]int{"a": 1}); !r.OK {
		t.Fatalf("POST JSON 应成功：%+v", r)
	}
}

func TestRemoteParsing(t *testing.T) {
	for in, want := range map[string]string{
		"https://GitLab.Example.com/a/b.git": "gitlab.example.com", "git@host.x:a/b.git": "host.x",
		"ssh://git@h.y:22/a/b": "h.y", "host:/abs/path": "", "": "", "plain": "",
	} {
		if got := RemoteHost(in); got != want {
			t.Errorf("RemoteHost(%q)：期望 %q 实得 %q", in, want, got)
		}
	}
	for in, want := range map[string]string{
		"https://h/a/b.git": "a/b", "git@h:g/s/r.git": "g/s/r", "https://h/repo": "", "x": "", "https://h/a/b/": "a/b",
	} {
		if got := ProjectPathOf(in); got != want {
			t.Errorf("ProjectPathOf(%q)：期望 %q 实得 %q", in, want, got)
		}
	}
}

func TestWarnOnMismatch(t *testing.T) {
	var got []string
	c := NewWith(conf, &recorder{}, Options{Tag: "t", Warn: func(m string) { got = append(got, m) }})
	c.ForRemote("https://github.com/a/b")
	if len(got) != 1 || !strings.Contains(got[0], "不一致") {
		t.Fatalf("主机不一致应说一行：%v", got)
	}
}
