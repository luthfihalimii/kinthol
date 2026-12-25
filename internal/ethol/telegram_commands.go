package ethol

import "strings"

func parseCommand(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "/") {
		fields := strings.Fields(text)
		if len(fields) == 0 {
			return ""
		}
		cmd := fields[0]
		if idx := strings.Index(cmd, "@"); idx != -1 {
			cmd = cmd[:idx]
		}
		return cmd
	}
	return commandTextAliases[strings.ToLower(text)]
}

// parseCommandArgs extracts the text following a leading slash command, ignoring
// the bot-mention suffix (e.g. "/reminder@bot off" -> "off"). Non-command
// aliases return an empty string.
func parseCommandArgs(text, cmd string) string {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") || cmd == "" {
		return ""
	}
	rest := strings.TrimSpace(text)
	if len(rest) >= len(cmd) && strings.HasPrefix(rest, cmd) {
		rest = rest[len(cmd):]
	} else {
		fields := strings.Fields(text)
		if len(fields) <= 1 {
			return ""
		}
		rest = strings.Join(fields[1:], " ")
	}
	if strings.HasPrefix(rest, "@") {
		if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
			rest = rest[sp+1:]
		} else {
			return ""
		}
	}
	return strings.TrimSpace(rest)
}
