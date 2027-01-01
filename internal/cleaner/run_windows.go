package cleaner

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/gitstate"
)

var errTimeout = errors.New("non è terminato entro il tempo limite")

// environment keeps the commands from asking, downloading or setting up anything.
var environment = []string{
	"NoDefaultCurrentDirectoryInExePath=1", // For the programs started by .cmd files.
	"CI=1",
	"NO_COLOR=1",
	"NPM_CONFIG_UPDATE_NOTIFIER=false",
	"COREPACK_ENABLE_NETWORK=0", // It stands in for yarn and pnpm, and can download them.
	"PIP_NO_INPUT=1",
	"PIP_DISABLE_PIP_VERSION_CHECK=1",
	"PYTHONUTF8=1",
	"UV_LOCK_TIMEOUT=30", // Seconds: uv waits for the other uv processes.
	"GOTOOLCHAIN=local",
	"DOTNET_NOLOGO=1",
	"DOTNET_CLI_TELEMETRY_OPTOUT=1",
	"DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
	"DOTNET_GENERATE_ASPNET_CERTIFICATE=false",
	"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1",
}

// run starts a program without window and input, and returns what it writes.
// When ctx is cancelled, or after the timeout, it stops also the programs that it
// started: a .cmd file is only the parent of the real program.
func (c *Cleaner) run(ctx context.Context, timeout time.Duration, program string, args []string) (string, error) {
	if err := os.MkdirAll(c.workDir, 0o700); err != nil {
		return "", err
	}
	job, err := newJob()
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(job)

	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTimeout)
	defer cancel()
	commandLine := ""
	if strings.EqualFold(filepath.Ext(program), ".cmd") {
		// Started directly, a .cmd file in a folder with "&" in its name would run
		// something else. The arguments are only those of the catalog.
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return "", err
		}
		commandLine = fmt.Sprintf(`cmd.exe /d /s /c ""%s" %s"`, program, strings.Join(args, " "))
		program, args = filepath.Join(system, "cmd.exe"), nil
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = c.workDir
	cmd.Env = append(os.Environ(), environment...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	gitstate.HideConsole(cmd)
	cmd.SysProcAttr.CmdLine = commandLine // Empty means the normal one.
	cmd.Cancel = func() error { return errors.Join(windows.TerminateJobObject(job, 1), cmd.Process.Kill()) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return "", err
	}
	// shortcut: a program started in the instant before this call would survive
	// the timeout. To close the gap start the process suspended.
	jobErr := cmd.Process.WithHandle(func(handle uintptr) {
		err = windows.AssignProcessToJobObject(job, windows.Handle(handle))
	})
	if err = cmp.Or(jobErr, err); err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		cmd.Process.Kill()
		cmd.Wait()
		return "", err
	}
	err = cmd.Wait()
	switch {
	case errors.Is(context.Cause(ctx), errTimeout):
		return "", errTimeout
	case ctx.Err() != nil:
		return "", errors.New("annullato")
	case err != nil:
		return "", fmt.Errorf("%w: %s", err, tail(cmp.Or(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()))))
	}
	return stdout.String(), nil
}

// newJob returns a group of processes that end when its handle is closed.
func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// tail keeps the end of an error message, where the reason usually is.
func tail(text string) string {
	const limit = 500
	if runes := []rune(strings.ToValidUTF8(text, "?")); len(runes) > limit {
		return "…" + string(runes[len(runes)-limit:])
	}
	return text
}
