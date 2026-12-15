//go:build !windows

package claude

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestShellPrefixPreservesShellIOAndExit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(err)
			}
			t.Setenv("HOME", t.TempDir())
			t.Setenv("ZDOTDIR", os.Getenv("HOME"))
			t.Setenv("CLAUDE_CODE_SHELL", path)
			t.Setenv("SHELL", "/nonexistent")
			cmd := exec.CommandContext(t.Context(), exe, `read -r line
printf '%s\n' "$line" "$KEPT_VALUE" "${ZSH_VERSION:+zsh}${BASH_VERSION:+bash}"
printf '%s\n' 'error output' >&2
exit 7`)
			cmd.Env = append(os.Environ(), "CLAUDIT_SHELL_PREFIX=1", "KEPT_VALUE=a 'quoted' value")
			cmd.Stdin = strings.NewReader("input with $dollar and 'quotes'\n")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err = cmd.Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 7 {
				t.Fatalf("exit: %v, stderr: %s", err, &stderr)
			}
			if got, want := stdout.String(), "input with $dollar and 'quotes'\na 'quoted' value\n"+shell+"\n"; got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
			if stderr.String() != "error output\n" {
				t.Errorf("stderr = %q", stderr.String())
			}
		})
	}
}

func TestShellPrefixRejectsMissingOrExtraCommands(t *testing.T) {
	t.Setenv("CLAUDIT_SHELL_PREFIX", "1")
	for _, args := range [][]string{nil, {"true", "false"}} {
		if handled, err := RunShellPrefix(args); !handled || err == nil {
			t.Errorf("RunShellPrefix(%q) = %v, %v", args, handled, err)
		}
	}
}
