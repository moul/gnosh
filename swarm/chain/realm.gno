package rules

import "chain/runtime"

var actions = make(map[string]*Action)

func caller(cur realm) string {
	prev := cur.Previous()
	if !prev.IsUser() || !allowed(prev.Address().String()) { panic("unknown worker") }
	return prev.Address().String()
}

func Reserve(cur realm, id string) string {
	owner := caller(cur)
	if !Fingerprint(id) { return "invalid" }
	a := actions[id]
	if a == nil {
		a = &Action{}
		actions[id] = a
	}
	return a.Reserve(owner, runtime.ChainHeight(), leaseBlocks)
}

func Submit(cur realm, id string, epoch int, digest string) string {
	owner := caller(cur)
	a := actions[id]
	if a == nil { return "invalid" }
	return a.Submit(owner, epoch, digest, runtime.ChainHeight())
}

func Render(id string) string {
	a := actions[id]
	if a == nil { return "0" }
	return a.View()
}
