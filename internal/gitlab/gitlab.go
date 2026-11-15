// Package gitlab 是带 GitLab token 的请求的唯一出口。
//
// 判据：
//  1. 没配 gitlab.url（必须 https）或没有 token → 不发请求，调用方按「没接入」静默放行。
//  2. 仓的 origin 主机必须**严格等于** gitlab.url 的主机，否则不发请求、放行，并在 stderr 留一行说明。
//  3. 每个请求的目标 URL 在发出前再核一次：协议必须是 https、host（含端口）与 gitlab.url 完全一致；
//     底层 Transport 外面再包一层同样的校验（防跳转 / 拼接出错）。请求地址只由 gitlab.url 拼出。
//  4. 不跟随任何跳转（3xx 直接按非 2xx 返回）。
//
// token 只放在 PRIVATE-TOKEN 请求头里，不进 URL、不进报错文本。
// 测试：config.Options.Transport 注入假传输层，断言请求次数与目标。
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
)

var (
	schemeRe = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
	scpRe    = regexp.MustCompile(`^(?:[^@\s/]+@)?([^:/\s]+):`)
)

// RemoteHost 把 remote URL（https / ssh:// / scp 形式 git@host:owner/repo）解析成小写主机名；认不出 → ""。
func RemoteHost(remote string) string {
	s := strings.TrimSpace(remote)
	if s == "" {
		return ""
	}
	if schemeRe.MatchString(s) {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}
	m := scpRe.FindStringSubmatchIndex(s)
	// `:(?!\/)`：冒号后紧跟 `/` 不算 scp 形式（RE2 无断言，这里显式判）
	if m == nil || (m[1] < len(s) && s[m[1]] == '/') {
		return ""
	}
	return strings.ToLower(s[m[2]:m[3]])
}

// ProjectPathOf 把 remote URL 解析成项目路径 `group/repo`（至少两段）；认不出 → ""。
func ProjectPathOf(remote string) string {
	s := strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(remote), ".git"), "/")
	if s == "" {
		return ""
	}
	if schemeRe.MatchString(s) {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = u.Path
	} else {
		i := strings.Index(s, ":")
		if i < 0 {
			return ""
		}
		s = s[i+1:]
	}
	p := strings.TrimLeft(s, "/")
	if !strings.Contains(p, "/") {
		return ""
	}
	return p
}

// Response 是一次 API 调用的结果。非 2xx 时 OK=false，但能解析的回包仍放在 Data 里。
type Response struct {
	OK     bool
	Status int
	Data   json.RawMessage
	Err    string
}

// Client 是一个已核过主机的 GitLab 客户端。
type Client struct {
	conf       config.GitLab
	base       *url.URL
	http       *http.Client
	warn       func(string)
	label      string
	configured bool
}

// Options 构造 Client 的可选项。
type Options struct {
	Tag  string       // 说明行前缀，如 "pipeline-green-guard"
	Warn func(string) // 说明行去向；nil = 丢弃（钩子自己决定要不要写 stderr）
}

// New 用配置构造客户端：GitLab 参数来自 c.GitLab()，传输层来自 c.Transport()。
func New(c *config.Config, o Options) *Client {
	return NewWith(c.GitLab(), c.Transport(), o)
}

// NewWith 用显式参数构造客户端（测试与少数需要覆盖参数的工具用）。
func NewWith(conf config.GitLab, rt http.RoundTripper, o Options) *Client {
	cl := &Client{conf: conf, warn: o.Warn, label: o.Tag}
	if cl.warn == nil {
		cl.warn = func(string) {}
	}
	if cl.label == "" {
		cl.label = "hooks"
	}
	if u, err := url.Parse(conf.URL); err == nil && conf.URL != "" && u.Scheme == "https" && u.Host != "" {
		cl.base = u
	}
	cl.configured = cl.base != nil && conf.Token != ""
	if cl.configured {
		cl.http = &http.Client{
			Transport: &guard{base: cl.base, next: rt},
			// 不跟随跳转：跳转目标可能是别的主机，token 不能被带过去
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return cl
}

// Configured 表示 URL（https）与 token 都齐了。
func (cl *Client) Configured() bool { return cl.configured }

// Allowed 判一个 URL 能不能带 token 发：https 且 host（含端口，忽略大小写）与 gitlab.url 一致。
func (cl *Client) Allowed(raw string) bool {
	if cl.base == nil {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return sameOrigin(cl.base, u)
}

func sameOrigin(base, u *url.URL) bool {
	return u.Scheme == "https" && base.Scheme == "https" && strings.EqualFold(u.Host, base.Host)
}

// ForRemote 把 origin 换成项目路径；未接入 / 主机不一致 / 认不出 → ok=false（不一致时说一行）。
func (cl *Client) ForRemote(remote string) (proj string, ok bool) {
	if !cl.configured {
		return "", false
	}
	h := RemoteHost(remote)
	if h == "" || h != strings.ToLower(cl.base.Hostname()) {
		shown := h
		if shown == "" {
			shown = "(认不出)"
		}
		cl.warn("[" + cl.label + "] origin 主机 " + shown + " 与 gitlab.url 主机 " + cl.base.Hostname() +
			" 不一致：不发带 token 的请求，放行。")
		return "", false
	}
	p := ProjectPathOf(remote)
	return p, p != ""
}

// GetJSON 是 GET `${gitlab.url}/api/v4${apiPath}`。
func (cl *Client) GetJSON(ctx context.Context, apiPath string) Response {
	return cl.Request(ctx, http.MethodGet, apiPath, nil)
}

const defaultTimeout = 8 * time.Second

// Request 发一次 API 请求（body 非 nil 就发 JSON）。apiPath 里的路径段调用方自己 url.PathEscape。
func (cl *Client) Request(ctx context.Context, method, apiPath string, body any) Response {
	if !cl.configured {
		return Response{Err: "没配 gitlab.url 或 GITLAB_TOKEN"}
	}
	full := strings.TrimRight(cl.conf.URL, "/") + "/api/v4" + apiPath
	if !cl.Allowed(full) {
		cl.warn("[" + cl.label + "] 请求目标不在 gitlab.url 主机上，已拒发。")
		return Response{Err: "refused"}
	}
	req, err := cl.newRequest(ctx, method, full, body)
	if err != nil {
		return Response{Err: cl.redact(err.Error())}
	}
	ctx2, cancel := context.WithTimeout(req.Context(), defaultTimeout)
	defer cancel()
	resp, err := cl.http.Do(req.WithContext(ctx2))
	if err != nil {
		return Response{Err: cl.redact(firstLine(err.Error()))}
	}
	defer resp.Body.Close()
	return decode(resp)
}

func (cl *Client) newRequest(ctx context.Context, method, full string, body any) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, full, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", cl.conf.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

const maxBody = 32 << 20

func decode(resp *http.Response) Response {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	r := Response{Status: resp.StatusCode}
	if err == nil && json.Valid(raw) {
		r.Data = json.RawMessage(raw)
	}
	switch {
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		r.Err = "HTTP " + strconv.Itoa(resp.StatusCode)
	case r.Data == nil:
		r.Err = "bad json"
	default:
		r.OK = true
	}
	return r
}

func (cl *Client) redact(s string) string {
	if cl.conf.Token == "" {
		return s
	}
	return strings.ReplaceAll(s, cl.conf.Token, "<REDACTED>")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// errRefused 是 guard 拒发时的错误。
var errRefused = errors.New("gitlab: 请求目标不在 gitlab.url 主机上，已拒发")

// guard 在真正的传输层外再核一次目标：任何不是 gitlab.url 同源 https 的请求都不发出。
type guard struct {
	base *url.URL
	next http.RoundTripper
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || !sameOrigin(g.base, req.URL) {
		return nil, errRefused
	}
	next := g.next
	if next == nil {
		next = http.DefaultTransport
	}
	return next.RoundTrip(req)
}
