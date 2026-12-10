package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type yamlLine struct {
	indent int
	text   string
}

// ParseYAMLOrJSON parses a structured YAML document (supporting nested maps, block lists,
// inline [a, b] arrays, comments, and scalars) or falls back to encoding/json for JSON inputs.
func ParseYAMLOrJSON(raw []byte) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	if trimmed[0] == '{' {
		var out map[string]any
		if err := json.Unmarshal(trimmed, &out); err != nil {
			return nil, err
		}
		return out, nil
	}

	var lines []yamlLine
	for _, rawLine := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		cleaned := stripYAMLComment(rawLine)
		if strings.TrimSpace(cleaned) == "" || strings.TrimSpace(cleaned) == "---" {
			continue
		}
		indent := 0
		for _, ch := range cleaned {
			if ch == ' ' {
				indent++
			} else if ch == '\t' {
				indent += 2
			} else {
				break
			}
		}
		lines = append(lines, yamlLine{
			indent: indent,
			text:   strings.TrimSpace(cleaned),
		})
	}
	if len(lines) == 0 {
		return map[string]any{}, nil
	}
	val, _, err := parseYAMLBlock(lines, 0, lines[0].indent)
	if err != nil {
		return nil, err
	}
	m, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("top-level YAML document must be a mapping")
	}
	return m, nil
}

func stripYAMLComment(s string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inDouble {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '#' && !inSingle && !inDouble {
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return s[:i]
			}
		}
	}
	return s
}

func parseYAMLBlock(lines []yamlLine, idx int, baseIndent int) (any, int, error) {
	if idx >= len(lines) {
		return map[string]any{}, idx, nil
	}
	if strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-" {
		return parseYAMLList(lines, idx, baseIndent)
	}
	return parseYAMLMap(lines, idx, baseIndent)
}

func parseYAMLMap(lines []yamlLine, idx int, baseIndent int) (map[string]any, int, error) {
	out := make(map[string]any)
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent < baseIndent {
			break
		}
		if strings.HasPrefix(ln.text, "- ") || ln.text == "-" {
			break
		}
		key, rest, ok := splitYAMLKeyVal(ln.text)
		if !ok {
			return nil, idx, fmt.Errorf("invalid YAML mapping line: %q", ln.text)
		}
		idx++
		if rest == "" {
			if idx < len(lines) && lines[idx].indent > ln.indent {
				child, nextIdx, err := parseYAMLBlock(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, nextIdx, err
				}
				out[key] = child
				idx = nextIdx
			} else {
				out[key] = map[string]any{}
			}
		} else {
			out[key] = parseYAMLScalarOrInline(rest)
		}
	}
	return out, idx, nil
}

func parseYAMLList(lines []yamlLine, idx int, baseIndent int) ([]any, int, error) {
	var out []any
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent < baseIndent {
			break
		}
		if !strings.HasPrefix(ln.text, "- ") && ln.text != "-" {
			break
		}
		itemText := strings.TrimSpace(strings.TrimPrefix(ln.text, "-"))
		idx++
		if itemText == "" {
			if idx < len(lines) && lines[idx].indent > ln.indent {
				child, nextIdx, err := parseYAMLBlock(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, nextIdx, err
				}
				out = append(out, child)
				idx = nextIdx
			}
			continue
		}
		if k, v, isKV := splitYAMLKeyVal(itemText); isKV {
			itemMap := make(map[string]any)
			if v == "" {
				if idx < len(lines) && lines[idx].indent > ln.indent {
					child, nextIdx, err := parseYAMLBlock(lines, idx, lines[idx].indent)
					if err != nil {
						return nil, nextIdx, err
					}
					itemMap[k] = child
					idx = nextIdx
				} else {
					itemMap[k] = ""
				}
			} else {
				itemMap[k] = parseYAMLScalarOrInline(v)
			}
			if idx < len(lines) && lines[idx].indent > ln.indent && !strings.HasPrefix(lines[idx].text, "- ") {
				extraMap, nextIdx, err := parseYAMLMap(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, nextIdx, err
				}
				for ek, ev := range extraMap {
					itemMap[ek] = ev
				}
				idx = nextIdx
			}
			out = append(out, itemMap)
			continue
		}
		out = append(out, parseYAMLScalarOrInline(itemText))
	}
	return out, idx, nil
}

func splitYAMLKeyVal(s string) (string, string, bool) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				k := unquoteYAML(strings.TrimSpace(s[:i]))
				v := strings.TrimSpace(s[i+1:])
				return k, v, k != ""
			}
		}
	}
	return "", "", false
}

func parseYAMLScalarOrInline(s string) any {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return []any{}
		}
		parts := splitInlineList(inner)
		arr := make([]any, 0, len(parts))
		for _, p := range parts {
			arr = append(arr, parseYAMLScalarOrInline(p))
		}
		return arr
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		var m map[string]any
		if json.Unmarshal([]byte(s), &m) == nil {
			return m
		}
	}
	if (strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`)) ||
		(strings.HasPrefix(s, `'`) && strings.HasSuffix(s, `'`)) {
		return unquoteYAML(s)
	}
	switch strings.ToLower(s) {
	case "true", "yes":
		return true
	case "false", "no":
		return false
	case "null", "~":
		return ""
	}
	if iv, err := strconv.ParseInt(s, 10, 64); err == nil {
		return iv
	}
	if fv, err := strconv.ParseFloat(s, 64); err == nil {
		return fv
	}
	return s
}

func splitInlineList(s string) []string {
	var out []string
	inSingle := false
	inDouble := false
	start := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == ',' && !inSingle && !inDouble {
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			if s[0] == '"' {
				if u, err := strconv.Unquote(s); err == nil {
					return u
				}
			}
			return s[1 : len(s)-1]
		}
	}
	return s
}
