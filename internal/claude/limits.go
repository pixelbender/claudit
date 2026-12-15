package claude

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pixelbender/claudit/internal/protocol"
)

// claude -p reads the rate-limit headers of the API only for a claude.ai login: with a token it
// drops them, and no rate_limit_event comes. With ANTHROPIC_LOG=debug its API client dumps the
// headers of every response on stdout, among the stream-json lines: claudit reads them there.
//
// What claude runs inherits its environment: a nested claude -p, a script or a server on the
// Anthropic SDK would dump on its own stdout. CLAUDE_CODE_SHELL_PREFIX points back to this
// executable: RunShellPrefix drops ANTHROPIC_LOG before running commands, hooks and MCP servers.

// claudeEnv is the environment claude runs in: claudit's own, ANTHROPIC_LOG=debug, and the shell
// prefix that keeps it from what claude runs, unless the user has a prefix of their own.
func claudeEnv() ([]string, error) {
	if runtime.GOOS == "windows" {
		// Respect Claude's native shell selection. Unix debug wrappers cannot be executed by
		// PowerShell/CMD; Windows uses the protocol's standard rate_limit_event messages.
		return os.Environ(), nil
	}
	env := append(os.Environ(), "ANTHROPIC_LOG=debug")
	if os.Getenv("CLAUDE_CODE_SHELL_PREFIX") != "" {
		return env, nil // theirs runs: what claude runs sees ANTHROPIC_LOG
	}
	// Keep the invocation path, including a Homebrew symlink, across binary upgrades.
	path, err := exec.LookPath(os.Args[0])
	if err != nil {
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if strings.Contains(path, " -") { // claude would take " -…" for flags
		return os.Environ(), nil
	}
	return append(env, "CLAUDE_CODE_SHELL_PREFIX="+path, "CLAUDIT_SHELL_PREFIX=1"), nil
}

// headerLine is one rate-limit header of such a dump, quoted as Bun or Node quote:
//
//	"anthropic-ratelimit-unified-5h-utilization": "0.25",
var headerLine = regexp.MustCompile(`^\s+["']?(anthropic-ratelimit-unified-[\w-]+)["']?: ["']([^"']*)["'],?$`)

// sgr is a colour of the dump, when the runtime is told to colour what it prints.
var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// debugLimits gathers the rate-limit headers dumped since the last stream-json line.
type debugLimits map[string]string

// line takes a line of claude's stdout. A stream-json line hands out the limits gathered before it.
func (d debugLimits) line(line []byte) (protocol.RateLimits, bool) {
	switch {
	case len(line) > 0 && line[0] == ' ': // the dumps indent their fields, stream-json is flush left
		if m := headerLine.FindSubmatch(sgr.ReplaceAll(line, nil)); m != nil {
			d[string(m[1])] = string(m[2])
		}
	case len(line) > 0 && line[0] == '{' && len(d) > 0:
		l, ok := headerLimits(d)
		clear(d)
		return l, ok
	}
	return protocol.RateLimits{}, false
}

// headerLimits reads the subscription's rate-limit windows from the headers of an API response as
// claude does: anthropic-ratelimit-unified-<window>-utilization and -reset, in unix seconds, and
// -status; and whether extra usage pays past them. Without a window it reports nothing.
func headerLimits(h map[string]string) (protocol.RateLimits, bool) {
	window := func(name string) *protocol.Window {
		used, err := strconv.ParseFloat(h["anthropic-ratelimit-unified-"+name+"-utilization"], 64)
		if err != nil {
			return nil
		}
		reset, err := strconv.ParseFloat(h["anthropic-ratelimit-unified-"+name+"-reset"], 64)
		if err != nil {
			return nil
		}
		return &protocol.Window{Used: used, ResetsAt: time.Unix(int64(reset), 0), Status: h["anthropic-ratelimit-unified-"+name+"-status"]}
	}
	l := protocol.RateLimits{Session: window("5h"), Week: window("7d"), Fable: window("7d_oi"),
		Overage: h["anthropic-ratelimit-unified-overage-status"]}
	return l, l.Session != nil || l.Week != nil || l.Fable != nil
}
