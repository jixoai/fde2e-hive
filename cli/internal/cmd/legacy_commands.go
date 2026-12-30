package cmd

import (
	"strings"
)

// legacyCommandHint turns cobra's unknown-command error into a migration hint
// for commands deleted under Alpha zero compatibility (hive-account-domains
// task 6.3). The deleted commands are never registered; this only adds a
// pointer on stderr while the exit code stays 2 (usage error).
func legacyCommandHint(message string) string {
	const prefix = `unknown command "`
	if !strings.HasPrefix(message, prefix) {
		return ""
	}
	rest := message[len(prefix):]
	end := strings.Index(rest, `"`)
	if end <= 0 {
		return ""
	}
	name := rest[:end]
	if hint, ok := legacyTopLevelHints[name]; ok {
		return hint
	}
	if strings.Contains(message, `for "hive accounts"`) {
		if hint, ok := legacyAccountsHints[name]; ok {
			return hint
		}
	}
	return ""
}

// legacyHintForArgs covers cobra errors that surface as "unknown flag" (for
// example `hive accounts grant <id> --capability ...` parses the old flag
// before reporting the unknown subcommand). It inspects the raw invocation
// tokens only to attach the migration hint; the error itself and exit code stay
// the usage error cobra produced.
func legacyHintForArgs(args []string) string {
	for i, token := range args {
		if hint, ok := legacyTopLevelHints[token]; ok {
			return hint
		}
		if token == "accounts" && i+1 < len(args) {
			next := args[i+1]
			if hint, ok := legacyAccountsHints[next]; ok {
				return hint
			}
		}
		if token == "sms" {
			for j := i + 1; j < len(args) && j <= i+3; j++ {
				next := args[j]
				if hint, ok := legacySMSGroupHints[next]; ok {
					return hint
				}
				if hint, ok := legacySMSReviewHints[next]; ok {
					return hint
				}
				if strings.HasPrefix(next, "-") {
					break
				}
			}
		}
	}
	return ""
}
