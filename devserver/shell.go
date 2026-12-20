package devserver

import "strings"

const shellSyntax = "|&;<>()$`\\\"'*?[#~=\n"

func ShellCommand(s string) []string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, shellSyntax) {
		return []string{"sh", "-c", s}
	}
	return strings.Fields(s)
}

func CommandText(cmd []string) string {
	if len(cmd) == 3 && cmd[0] == "sh" && cmd[1] == "-c" {
		return cmd[2]
	}
	return strings.Join(cmd, " ")
}
