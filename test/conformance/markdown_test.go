//declscope:shared // both generated documents name things and write tables alike

package conformance

import "strings"

func roleName(role string) string {
	return map[string]string{
		"control-client": "Control-Client", "server": "Server", "session-sender": "Session-Sender", "session-reflector": "Session-Reflector",
	}[role]
}

func profileName(p string) string {
	return map[string]string{profileFull: "TWAMP Full", profileLight: "TWAMP Light", profileSTAMP: "STAMP"}[p]
}

// cell makes s fit a cell of a table.
func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("|", `\|`, "<", "&lt;", "*", `\*`).Replace(s)
}

func list(s []string) string {
	if len(s) == 0 {
		return "–"
	}
	return strings.Join(s, ", ")
}
