package pushparse

import (
	"reflect"
	"testing"
)

// push 命令解析的全部形态。
func TestPushedBranches(t *testing.T) {
	cases := []struct {
		name, cmd, cur string
		want           []string
	}{
		{"裸 push → 当前分支", "git push", "feat/x", []string{"feat/x"}},
		{"裸 push 且当前分支未知 → 空", "git push", "", []string{}},
		{"push origin br", "git push origin feat/x", "main", []string{"feat/x"}},
		{"显式 refspec", "git push origin feat/x:feat/x", "main", []string{"feat/x"}},
		{"带 -o 的 MR 参数不被当分支", "git push -o merge_request.create -o merge_request.draft origin feat/x:feat/x", "main", []string{"feat/x"}},
		{"git -C dir push", "git -C /tmp/r push origin feat/x", "main", []string{"feat/x"}},
		{"refs/heads 前缀剥掉", "git push origin refs/heads/feat/x", "main", []string{"feat/x"}},
		{"删远端分支不算", "git push origin :feat/x", "main", []string{}},
		{"--delete 不算", "git push --delete origin feat/x", "main", []string{}},
		{"--tags 不算", "git push --tags origin", "main", []string{}},
		{"refs/tags 不算", "git push origin refs/tags/v1", "main", []string{}},
		{"不是 push 的命令", "git log --oneline -1", "main", []string{}},
		{"一条命令两段 push", "git push origin a && git push origin b", "main", []string{"a", "b"}},
		{"echo 里提到 push 不算", `echo "记得 git push origin x"`, "main", []string{}},
		{"环境变量前缀仍算真 push", "SKIP_X=1 git push origin feat/x", "main", []string{"feat/x"}},
		// @positive-control: push 命令带重定向是常态；这条不出 fix/x 就是解析器坏了
		{"尾部 2>&1 | tail 不被当分支", "git push -q origin HEAD:refs/heads/fix/x 2>&1 | tail -2", "main", []string{"fix/x"}},
		{"HEAD:dst 取右半边", "git push origin HEAD:feat/y", "main", []string{"feat/y"}},
		{"HEAD → 当前分支", "git push origin HEAD", "feat/z", []string{"feat/z"}},
		{"-o 的值紧跟在 push 后也不被当分支", "git push -o merge_request.create origin feat/x", "main", []string{"feat/x"}},
		{"分离式重定向 > out 不被当分支", "git push origin feat/x > /tmp/out.log", "main", []string{"feat/x"}},
		{"--force-with-lease=… 不吃掉 remote", "git push --force-with-lease=refs/heads/b:abc123 origin b 2>/dev/null", "main", []string{"b"}},
		{"cd 之后接 push（最常见形态）", "cd ~/src/r && git push origin feat/x:feat/x", "main", []string{"feat/x"}},
		{"+ 强推前缀剥掉", "git push origin +feat/x", "main", []string{"feat/x"}},
		{"子 shell 括号", "(cd /a && git push origin feat/x)", "main", []string{"feat/x"}},
		{"去重", "git push origin a && git push origin a", "main", []string{"a"}},
	}
	for _, tc := range cases {
		if got := PushedBranches(tc.cmd, tc.cur); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestSegments(t *testing.T) {
	got := Segments("a 2>&1 | b; c && d || e |& f\ng")
	want := []string{"a 2>&1 ", " b", " c ", " d ", " e |& f", "g"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("期望 %q 实得 %q", want, got)
	}
}

func TestParseSeg(t *testing.T) {
	p := ParseSeg("git push --repo x -o a origin br > out")
	if p.Remote != "origin" || !reflect.DeepEqual(p.Branches, []string{"br"}) {
		t.Fatalf("取值型旗标 / 重定向处理不对：%+v", p)
	}
	if p := ParseSeg("git status"); p.Remote != "" {
		t.Fatalf("没有 push 的段应为空：%+v", p)
	}
}
