package wsl

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
)

// TestActionsInRealDistribution empties and deletes only inside a folder that it
// creates in the home of a real distribution, and removes at the end.
func TestActionsInRealDistribution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
			t.Fatalf("%q: %v", args, err)
		}
		return out
	}
	home := strings.TrimSuffix(run("printenv", "HOME"), "\n")
	root := strings.TrimSuffix(run("mktemp", "--directory", home+"/pc-cleaner-test-XXXXXXXX"), "\n")
	if !strings.HasPrefix(root, home+"/pc-cleaner-test-") || strings.ContainsAny(root, "\n ") {
		t.Fatalf("unexpected folder %q", root)
	}
	t.Cleanup(func() {
		if out, err := newDistribution(names[n]).command(context.Background(), "rm", "-r", "-f", "--", root).CombinedOutput(); err != nil {
			t.Errorf("the folder %s was not deleted: %v %s", root, err, out)
		}
	})
	if err := guard.AllowWSLTestFolder(d.name, root); err != nil {
		t.Fatal(err)
	}

	// Only the home is fake: inside it everything is as in the real one.
	fakeHome := root + "/home"
	command := d.command
	d.command = func(ctx context.Context, args ...string) *exec.Cmd {
		if args[0] == "printenv" {
			args = []string{"printf", "%s\n", fakeHome}
		}
		return command(ctx, args...)
	}
	s := system{d, &Systems{newDistribution: func(string) distribution { return d }}}

	const strange = "-strano 'apici' \"doppi\"\na capo $HOME `x` [a]* \\"
	outside := fakeHome + "/outside"
	run("mkdir", "-p", outside)
	run("touch", outside+"/file")
	for _, name := range []string{"emptied ", "deleted "} {
		folder := fakeHome + "/" + name + strange
		run("mkdir", "-p", folder+"/"+strange, folder+"/keep "+strange)
		run("dd", "if=/dev/zero", "of="+folder+"/"+strange+"/big", "bs=1M", "count=1", "conv=fsync", "status=none")
		run("touch", folder+"/-rf", folder+"/keep "+strange+"/file")
		run("ln", "-s", outside, folder+"/link")
	}
	const mb = 1 << 20

	// The names must arrive whole, above all those to leave untouched.
	folder := fakeHome + "/emptied " + strange
	keep := folder + "/keep " + strange
	if got := s.Empty(ctx, folder, []string{keep}); got.State != inventory.OutcomeDone || got.Freed < mb {
		t.Errorf("Empty() = %+v", got)
	}
	left := strings.Split(strings.TrimSuffix(run("find", folder, "-print0"), "\x00"), "\x00")
	slices.Sort(left)
	if want := []string{folder, keep, keep + "/file"}; !slices.Equal(left, want) {
		t.Errorf("left %q, want %q", left, want)
	}

	if got := s.Delete(ctx, fakeHome+"/deleted "+strange, nil); got.State != inventory.OutcomeDone || got.Freed < mb {
		t.Errorf("Delete() = %+v", got)
	}
	left = strings.Split(strings.TrimSuffix(run("find", fakeHome, "-mindepth", "1", "-maxdepth", "1", "-print0"), "\x00"), "\x00")
	slices.Sort(left)
	if want := []string{folder, outside}; !slices.Equal(left, want) {
		t.Errorf("left %q, want %q", left, want)
	}
	run("test", "-f", outside+"/file")

	for _, forbidden := range []string{home, root, fakeHome, "/usr", fakeHome + "/outside/.."} {
		if got := s.Delete(ctx, forbidden, nil); got.State != inventory.OutcomeNotDone {
			t.Errorf("Delete(%q) = %+v", forbidden, got)
		}
	}
}
