package guard

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRealPathOfMappedDrive(t *testing.T) {
	dir := testFolder(t)
	inside := mkdir(t, dir, "a")
	for letter := 'Z'; letter > 'D'; letter-- {
		drive := string(letter) + ":"
		if _, err := os.Lstat(drive + `\`); err == nil {
			continue
		}
		if err := exec.Command("subst", drive, dir).Run(); err != nil {
			continue // For example an empty card reader.
		}
		t.Cleanup(func() {
			if out, err := exec.Command("subst", drive, "/D").CombinedOutput(); err != nil {
				t.Errorf("subst /D: %v: %s", err, out)
			}
		})
		if got, err := RealPath(drive + `\a`); err != nil || !strings.EqualFold(got, inside) {
			t.Errorf("RealPath = %q, %v; want %q", got, err, inside)
		}
		return
	}
	t.Skip("no free drive letter")
}
