package ui

import "testing"

func TestHostPathLexicalWindowsAndUnix(t *testing.T) {
	cases := []struct{ path, base string }{
		{`C:\Users\me\proj `, "proj "},
		{`C:\Users\me\proj\`, "proj"},
		{`C:\`, `C:\`},
		{`C:\目录\文件 名 `, "文件 名 "},
		{`C:\目录\文件 名\`, "文件 名"},
		{`\\server\share\dir`, "dir"},
		{"/home/space ", "space "},
		{"/", "/"},
		{"/repo/", "repo"},
	}
	for _, c := range cases {
		if got := hostPathBase(c.path); got != c.base {
			t.Errorf("hostPathBase(%q) = %q, want %q", c.path, got, c.base)
		}
	}
	if !workspacePathEqual(`C:\Repo\`, `c:/repo`) {
		t.Fatal("Windows paths should compare case-insensitively across separators")
	}
	if workspacePathEqual(`C:\Repo `, `C:\Repo`) {
		t.Fatal("Windows comparison must preserve trailing spaces")
	}
	if !workspacePathEqual(`C:\目录\文件 名\`, `c:/目录/文件 名`) {
		t.Fatal("Windows comparison must handle Unicode and spaces")
	}
	if workspacePathEqual(`C:\目录\文件 名 `, `C:\目录\文件 名`) {
		t.Fatal("Windows Unicode comparison must preserve trailing spaces")
	}
	if workspacePathEqual("/Repo", "/repo") {
		t.Fatal("Unix paths are case-sensitive")
	}
	if !workspacePathEqual("/a/b/", "/a/b") {
		t.Fatal("Unix trailing separator should compare equal")
	}
	if workspacePathEqual("/a/b ", "/a/b") {
		t.Fatal("Unix path trailing space must be preserved")
	}
}

func TestHostPathWorktreeRepoAcrossHostOS(t *testing.T) {
	cases := []struct{ path, want string }{
		{`C:\repo\.amate-worktrees\feat-x`, `C:\repo`},
		{`C:\Program Files\repo\.amate-worktrees\feat-x`, `C:\Program Files\repo`},
		{`\\server\share\repo\.amate-worktrees\feat-x`, `\\server\share\repo`},
		{`/repo/.amate-worktrees/feat-x`, `/repo`},
		{`/.amate-worktrees/feat-x`, `/`},
		{`/repo/other/feat-x`, ``},
		{``, ``},
	}
	for _, c := range cases {
		if got := hostPathWorktreeRepo(c.path); got != c.want {
			t.Errorf("hostPathWorktreeRepo(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

func TestHostPathBreadcrumbsPreserveSegments(t *testing.T) {
	names, paths := hostPathBreadcrumbs(`C:\Users\me `)
	wantNames := []string{"Root", "Users", "me "}
	wantPaths := []string{`C:\`, `C:\Users`, `C:\Users\me `}
	if len(names) != len(wantNames) || len(paths) != len(wantPaths) {
		t.Fatalf("windows crumbs = %v / %v", names, paths)
	}
	for i := range wantNames {
		if names[i] != wantNames[i] || paths[i] != wantPaths[i] {
			t.Fatalf("windows crumb %d = %q/%q, want %q/%q", i, names[i], paths[i], wantNames[i], wantPaths[i])
		}
	}
	names, paths = hostPathBreadcrumbs(`C:\`)
	if len(names) != 1 || names[0] != "Root" || len(paths) != 1 || paths[0] != `C:\` {
		t.Fatalf("windows drive root crumbs = %v / %v", names, paths)
	}
	names, paths = hostPathBreadcrumbs(`C:\文档\子 目录`)
	wantNames = []string{"Root", "文档", "子 目录"}
	wantPaths = []string{`C:\`, `C:\文档`, `C:\文档\子 目录`}
	if len(names) != len(wantNames) || len(paths) != len(wantPaths) {
		t.Fatalf("windows unicode crumbs = %v / %v", names, paths)
	}
	for i := range wantNames {
		if names[i] != wantNames[i] || paths[i] != wantPaths[i] {
			t.Fatalf("windows unicode crumb %d = %q/%q, want %q/%q", i, names[i], paths[i], wantNames[i], wantPaths[i])
		}
	}
	if hostPathSeparator(`C:\文档`) != `\` || hostPathSeparator("/home") != "/" {
		t.Fatal("hostPathSeparator mismatch")
	}
	names, paths = hostPathBreadcrumbs("/home/a b/")
	wantNames = []string{"Root", "home", "a b"}
	wantPaths = []string{"/", "/home", "/home/a b"}
	if len(names) != len(wantNames) || len(paths) != len(wantPaths) {
		t.Fatalf("unix crumbs = %v / %v", names, paths)
	}
	for i := range wantNames {
		if names[i] != wantNames[i] || paths[i] != wantPaths[i] {
			t.Fatalf("unix crumb %d = %q/%q, want %q/%q", i, names[i], paths[i], wantNames[i], wantPaths[i])
		}
	}
}
