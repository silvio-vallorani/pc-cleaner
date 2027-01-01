package wsl

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRealDistribution analyses a small folder that it creates in the home of a
// real distribution, and deletes only that folder.
func TestRealDistribution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	names, _ := listNames(ctx)
	n := slices.IndexFunc(names, func(name string) bool { return !ofDocker(name) })
	if n < 0 {
		t.Skip("no WSL distribution")
	}
	d := newDistribution(names[n])
	run := func(args ...string) string {
		t.Helper()
		out, err := d.output(ctx, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return strings.TrimSuffix(out, "\n")
	}
	if _, err := d.output(ctx, "git", "--version"); err != nil {
		t.Skip("git is not installed in the distribution")
	}
	home := run("printenv", "HOME")
	root := run("mktemp", "--directory", home+"/pc-cleaner-test-XXXXXXXX")
	if !strings.HasPrefix(root, home+"/pc-cleaner-test-") {
		t.Fatalf("unexpected folder %q", root)
	}
	t.Cleanup(func() {
		if out, err := newDistribution(names[n]).command(context.Background(), "rm", "-r", "--", root).CombinedOutput(); err != nil {
			t.Errorf("the folder %s was not deleted: %v %s", root, err, out)
		}
	})

	repo := root + "/home/con 'apici' e\na capo"
	run("git", "init", "--quiet", repo)
	run("touch", repo+"/nuovo")

	// The folder plays the part of the root, with its own home inside.
	d.root = root
	command := d.command
	d.command = func(ctx context.Context, args ...string) *exec.Cmd {
		if args[0] == "printenv" {
			args = []string{"printf", "%s\n", root + "/home"}
		}
		return command(ctx, args...)
	}
	items, _, _, err := d.analyze(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Path == repo {
			if !slices.Equal(item.BlockReasons, []string{"Contiene modifiche"}) {
				t.Errorf("BlockReasons = %q", item.BlockReasons)
			}
			return
		}
	}
	t.Errorf("repository not found: %+v", items)
}
