// Package chain carries the Gno sources of the mission-lease realm.
//
// The lease transition rules live in the rules package and are compiled both
// as Go (for the shared daemon and the tests) and as Gno (deployed with the
// realm). The swarm-chain command deploys them to a disposable dev chain.
package chain

import _ "embed"

// TransitionSource is rules/state.go, deployed verbatim as state.gno.
//
//go:embed rules/state.go
var TransitionSource string

// RealmSource is the realm entry point, deployed as coord.gno.
//
//go:embed realm.gno
var RealmSource string
