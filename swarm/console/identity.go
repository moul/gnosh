package console

import (
	"net/http"
	"os"
	"strings"
)

type identity struct {
	Role     string `json:"role"`
	Identity string `json:"identity,omitempty"`
}

type accessPolicy struct {
	header        string
	admins        map[string]bool
	legacyControl bool
}

func newAccessPolicy(cfg Config) accessPolicy {
	p := accessPolicy{header: cfg.IdentityHeader, admins: make(map[string]bool)}
	if p.header == "" {
		p.legacyControl = cfg.DaemonSocket != "" && os.Getenv("SWARM_CONSOLE_CONTROL_STUB") == "1"
		return p
	}
	for s := range strings.SplitSeq(cfg.Admins, ",") {
		if id := strings.TrimSpace(s); id != "" {
			p.admins[id] = true
		}
	}
	return p
}

func (p accessPolicy) resolve(r *http.Request) identity {
	if p.legacyControl {
		return identity{Role: "admin"}
	}
	if p.header != "" {
		values := r.Header.Values(p.header)
		if len(values) == 1 && p.admins[values[0]] {
			return identity{Role: "admin", Identity: values[0]}
		}
	}
	return identity{Role: "viewer"}
}
