package claude

// RunShellPrefix is unused on Windows, where Claude selects its native shell.
func RunShellPrefix(args []string) (bool, error) {
	return false, nil
}
