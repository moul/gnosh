package swarm

import (
	"runtime/debug"
	"sync"
)

var (
	buildOnce sync.Once
	build     string
)

// Build identifies this swarm build: the main module version when it was
// built from a tagged module, else the VCS revision (with "-dirty" when the
// tree had changes), else "devel".
func Build() string {
	buildOnce.Do(func() {
		build = "devel"
		info, ok := debug.ReadBuildInfo()
		if !ok {
			return
		}
		if v := info.Main.Version; v != "" && v != "(devel)" {
			build = v
			return
		}
		rev, dirty := "", ""
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				if s.Value == "true" {
					dirty = "-dirty"
				}
			}
		}
		if rev != "" {
			build = rev[:min(12, len(rev))] + dirty
		}
	})
	return build
}

// Stamp is what every journal entry records about the software that
// wrote it, so runs and scores can be compared across versions.
type Stamp struct {
	Build  string `json:"build"`
	Driver string `json:"driver,omitempty"`
	Engine string `json:"engine,omitempty"`
}

// SetStamp sets the driver name the store stamps on new entries; the build
// and engine id are filled at Open.
func (s *Store) SetStamp(driver string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stamp.Driver = driver
}

// Stamp returns the store's current stamp.
func (s *Store) Stamp() Stamp {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stamp
}

func (s Stamp) apply(e *JournalEntry) {
	if e.Build == "" {
		e.Build = s.Build
	}
	if e.Driver == "" {
		e.Driver = s.Driver
	}
	if e.Engine == "" {
		e.Engine = s.Engine
	}
}
