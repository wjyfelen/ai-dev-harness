// Package knowledge_mrs lists pending knowledge changes without writing to GitLab.
package knowledge_mrs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

const Name = "knowledge-mrs"

var keyPattern = regexp.MustCompile("^[a-z0-9]+([._-][a-z0-9]+)*$")

func init() {
	registry.RegisterTool(registry.Tool{Name: Name, Status: registry.Implemented, Summary: "只读查询知识仓 Open MR（含 Draft）", Run: run,
		Describe: map[string]any{"tool": Name, "purpose": "按知识点查找候选 MR，复用前核对来源及 diff", "usage": "harness tool knowledge-mrs [knowledge-id]", "response": "JSON array. Nonzero exit means unknown, never an empty match."}})
}

type item struct {
	IID     int    `json:"iid"`
	Title   string `json:"title"`
	Branch  string `json:"source_branch"`
	Target  string `json:"target_branch"`
	Draft   bool   `json:"draft"`
	URL     string `json:"web_url"`
	Source  int    `json:"source_project_id"`
	Project int    `json:"target_project_id"`
}
type row struct {
	item
	Description string `json:"description"`
}

func matches(r row, key string) bool {
	if key == "" || r.Branch == "kb/faq/"+key || strings.HasPrefix(r.Branch, "kb/faq/"+key+"/") {
		return true
	}
	for _, line := range strings.Split(r.Description, "\n") {
		if strings.TrimSpace(line) == "Knowledge-Key: "+key {
			return true
		}
	}
	return false
}

func list(ctx context.Context, get func(context.Context, string) gitlab.Response, project, key string) ([]item, error) {
	result := []item{}
	seen := map[int]bool{}
	for page := 1; page <= 100; page++ {
		path := fmt.Sprintf("/projects/%s/merge_requests?state=opened&scope=all&order_by=created_at&sort=asc&per_page=100&page=%d", url.PathEscape(project), page)
		res := get(ctx, path)
		var rows []row
		if !res.OK || json.Unmarshal(res.Data, &rows) != nil || rows == nil {
			return nil, fmt.Errorf("无法确认 Open MR 列表 (page %d, HTTP %d)", page, res.Status)
		}
		for _, r := range rows {
			if r.IID <= 0 || seen[r.IID] {
				return nil, fmt.Errorf("MR 列表异常或分页变化，请重查")
			}
			seen[r.IID] = true
			if matches(r, key) {
				result = append(result, r.item)
			}
		}
		if len(rows) < 100 {
			return result, nil
		}
	}
	return nil, fmt.Errorf("MR 分页未读完")
}

func run(e *registry.Env) int {
	key := ""
	if len(e.Args) > 1 || (len(e.Args) == 1 && !keyPattern.MatchString(e.Args[0])) {
		fmt.Fprintln(e.Stderr, "usage: harness tool knowledge-mrs [knowledge-id]")
		return 2
	}
	if len(e.Args) == 1 {
		key = e.Args[0]
	}
	repo := e.Config.Path("knowledgeRepo", "", "HARNESS_KNOWLEDGE_REPO")
	if repo == "" || e.Config.Cmd("git") == "" {
		fmt.Fprintln(e.Stderr, "请配置 knowledgeRepo 和 commands.git")
		return 2
	}
	remote, err := toolutil.Git(e.Ctx, e.Config, repo, 10*time.Second, "remote", "get-url", "origin")
	if err != nil {
		fmt.Fprintln(e.Stderr, "无法读取知识仓 origin")
		return 2
	}
	cl := gitlab.New(e.Config, gitlab.Options{Tag: Name})
	project, ok := cl.ForRemote(strings.TrimSpace(remote))
	if !ok {
		fmt.Fprintln(e.Stderr, "请核对知识仓 origin、gitlab.url 与 GITLAB_TOKEN")
		return 2
	}
	result, err := list(e.Ctx, cl.GetJSON, project, key)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	toolutil.PrintJSON(e.Stdout, result)
	return 0
}
