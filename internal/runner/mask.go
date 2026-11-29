package runner

import (
	"strings"

	"github.com/Rogsiel/medic/internal/redact"
)

// maskResult masks user-supplied strings before a result reaches any report.
func maskResult(m *strings.Replacer, r *Result) {
	if m == nil {
		return
	}
	r.ID = m.Replace(r.ID)
	r.Name = m.Replace(r.Name)
	r.Message = m.Replace(r.Message)
	r.Target = m.Replace(r.Target)
	r.Remediation = m.Replace(r.Remediation)
	r.DependsOn = redact.Strings(m, r.DependsOn)
	r.Tags = redact.Strings(m, r.Tags)
	r.Details = maskMap(m, r.Details)
}

func maskValue(m *strings.Replacer, v any) any {
	switch x := v.(type) {
	case string:
		return m.Replace(x)
	case []string:
		return redact.Strings(m, x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = maskValue(m, e)
		}
		return out
	case map[string]any:
		return maskMap(m, x)
	}
	return v
}

func maskMap(m *strings.Replacer, values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	for k, v := range values {
		key := m.Replace(k)
		if _, exists := out[key]; exists {
			// Do not choose a value arbitrarily if redaction makes keys identical.
			out[key] = redact.Replacement
		} else {
			out[key] = maskValue(m, v)
		}
	}
	return out
}
