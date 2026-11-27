package snippet

import "strings"

// BuiltinVariables are filled from the current host/pane context instead of
// being prompted for. The list mirrors the frontend renderer.
var BuiltinVariables = []string{"host", "user", "hostname", "date", "cwd", "selection"}

// Render substitutes ${name} and ${name:-default} in body using values. It
// returns the rendered text and every referenced variable that had neither a
// value nor a fallback, in first-seen order. A literal $$ becomes one $, and
// anything that does not parse as a variable is emitted verbatim. The rules
// intentionally match the frontend renderer so the AI and the snippets panel
// produce the same command for the same inputs.
func Render(body string, values map[string]string) (string, []string) {
	var out strings.Builder
	out.Grow(len(body))

	var missing []string
	seen := make(map[string]bool)

	for i := 0; i < len(body); {
		ch := body[i]
		if ch != '$' {
			out.WriteByte(ch)
			i++
			continue
		}
		if i+1 < len(body) && body[i+1] == '$' {
			out.WriteByte('$')
			i += 2
			continue
		}
		if i+1 < len(body) && body[i+1] == '{' {
			if end := strings.IndexByte(body[i+2:], '}'); end >= 0 {
				inner := body[i+2 : i+2+end]
				if name, fallback, ok := parseRenderVar(inner); ok {
					switch raw := values[name]; {
					case raw != "":
						out.WriteString(raw)
					case fallback != "":
						out.WriteString(fallback)
					default:
						out.WriteString("${" + name + "}")
						if !seen[name] {
							seen[name] = true
							missing = append(missing, name)
						}
					}
					i += end + 3
					continue
				}
			}
		}
		// Not a variable or escape: keep the dollar sign as written.
		out.WriteByte(ch)
		i++
	}
	return out.String(), missing
}

func parseRenderVar(inner string) (name, fallback string, ok bool) {
	name = inner
	if idx := strings.Index(inner, ":-"); idx >= 0 {
		name = inner[:idx]
		fallback = inner[idx+2:]
	}
	name = strings.TrimSpace(name)
	if !varNamePattern.MatchString(name) {
		return "", "", false
	}
	return name, fallback, true
}
