package console

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Run payloads include arbitrary tool JSON (including object keys and nested
// metadata) and captured JSON inside display strings. Apply the note policy
// here, before any of it reaches the viewer's browser.
func viewerRun(body []byte) ([]byte, error) {
	var run map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&run); err != nil {
		return nil, err
	}
	delete(run, "waiting")
	delete(run, "retry")
	// The mission, todo, run and session identifiers are route parameters in
	// the existing console. Redact the receipt's free text independently.
	if a, ok := run["attempt"].(map[string]any); ok {
		for _, k := range []string{"output", "error", "why", "model", "engine_version", "engine", "driver", "build", "worker"} {
			if v, ok := a[k]; ok {
				a[k] = publicRunValue(v)
			}
		}
	}
	for _, key := range []string{"trace", "prompt"} {
		run[key] = publicRunValue(run[key])
	}
	return json.Marshal(run)
}

func publicRunValue(v any) any {
	switch x := v.(type) {
	case string:
		trimmed := strings.TrimSpace(x)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var nested any
			d := json.NewDecoder(strings.NewReader(x))
			d.UseNumber()
			if json.Valid([]byte(x)) && d.Decode(&nested) == nil {
				b, _ := json.Marshal(publicRunValue(nested))
				return string(b)
			}
			// A cut JSON field may end inside an identity value.
			if strings.HasSuffix(trimmed, "…") {
				return "Structured content shortened at capture."
			}
		}
		return publicNoteText(x)
	case []any:
		for i, v := range x {
			x[i] = publicRunValue(v)
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, v := range x {
			switch strings.ToLower(k) {
			case "by", "author", "email", "identity":
				continue
			}
			out[publicNoteText(k)] = publicRunValue(v)
		}
		return out
	}
	return v
}
