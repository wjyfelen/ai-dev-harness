package commitgate

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestIsCommitAndDashC(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"git commit -m x", true},
		{"SKIP_X=1 git commit -m a", true},
		{`A="x y" git commit`, true},
		{"git -C /r commit -m a", true},
		{"cd x && git commit", true},
		{"(git commit)", true},
		{`echo "git commit"`, false},
		{"git commit-tree x", false},
		{"git commit_x", false},
		{"git commit-tree x; git commit -m y", true},
		{"mygit commit", false},
	}
	for _, c := range cases {
		if got := IsCommit(c.cmd); got != c.want {
			t.Errorf("IsCommit(%q) = %v，期望 %v", c.cmd, got, c.want)
		}
	}
	if DashC("git -C ../r commit") != "../r" || DashC("git commit") != "" {
		t.Error("DashC 取值不对")
	}
}

func TestResolveAndSpecs(t *testing.T) {
	if Resolve("/a", "b/../c") != "/a/c" || Resolve("/a", "/x/") != "/x" {
		t.Error("Resolve：相对路径接在 cwd 后、绝对路径原样")
	}
	got := PkgSpecs(`go test -gcflags="all=-N -l" -timeout 10m ./a example/b/... x`, "test", ".")
	if !reflect.DeepEqual(got, []string{"./a", "example/b/..."}) {
		t.Errorf("PkgSpecs = %v", got)
	}
	if !reflect.DeepEqual(PkgSpecs("golangci-lint run", "run", "./..."), []string{"./..."}) {
		t.Error("没给包参数应取默认")
	}
}

func TestRunsStore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s", "x.json")
	runs := []Coverage{{Root: "/a", TS: 1}, {Root: "/b", TS: 2}, {Root: "/c", TS: 3}}
	if err := SaveRuns(p, runs, 2); err != nil {
		t.Fatal(err)
	}
	got := LoadRuns(p, func(r Coverage) bool { return r.TS >= 3 })
	if len(got) != 1 || got[0].Root != "/c" {
		t.Errorf("应只留最新 2 条再按 keep 过滤，得 %+v", got)
	}
	if LoadRuns(filepath.Join(t.TempDir(), "none.json"), func(Coverage) bool { return true }) != nil {
		t.Error("读不到应为空")
	}
	if !IsCovered("/a/b", 1, []Coverage{{Root: "/a", Recursive: true, TS: 1}}) || IsCovered("/ab", 1, []Coverage{{Root: "/a", Recursive: true, TS: 1}}) {
		t.Error("IsCovered 前缀判定不对")
	}
}
