//go:build !windows

package claude

import (
	"errors"
	"os"
	"syscall"
)

const shellPrefix = `unset ANTHROPIC_LOG CLAUDE_CODE_SHELL_PREFIX CLAUDIT_SHELL_PREFIX
for sh in "$CLAUDE_CODE_SHELL" "$SHELL"; do
	case $sh in *bash*|*zsh*) [ -x "$sh" ] && exec "$sh" -c "$1" ;; esac
done
for sh in zsh bash; do
	command -v "$sh" >/dev/null 2>&1 && exec "$sh" -c "$1"
done
exec /bin/sh -c "$1"
`

// RunShellPrefix handles Claude's shell-wrapper invocation before the TUI starts.
// Exec preserves stdin, exit status and signals, without a temporary wrapper file.
func RunShellPrefix(args []string) (bool, error) {
	if os.Getenv("CLAUDIT_SHELL_PREFIX") != "1" {
		return false, nil
	}
	if len(args) != 1 {
		return true, errors.New("shell prefix expects exactly one command")
	}
	return true, syscall.Exec("/bin/sh", []string{"sh", "-c", shellPrefix, "claudit-shell", args[0]}, os.Environ())
}
