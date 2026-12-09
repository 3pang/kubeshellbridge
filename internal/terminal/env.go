package terminal

import "strings"

// ShellEnv builds the environment for the interactive shell. Bootstrap
// credentials stay in the gateway process and are not copied into the shell.
func ShellEnv(parent []string, home, cluster string) []string {
	drop := map[string]struct{}{
		"ADMIN_PASSWORD": {},
		"ADMIN_USERNAME": {},
		"HOME":           {},
		"TERM":           {},
		"CLUSTER_NAME":   {},
		"SHELL":          {},
		"LANG":           {},
		"LC_ALL":         {},
	}
	out := make([]string, 0, len(parent)+8)
	for _, e := range parent {
		k, _, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		if _, skip := drop[k]; skip {
			continue
		}
		out = append(out, e)
	}
	out = append(out,
		"HOME="+home,
		"TERM=xterm-256color",
		"CLUSTER_NAME="+cluster,
		"SHELL=/bin/bash",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
	)
	return out
}
