package demo

// The "v2.0 launch" programme: three roadmaps (Platform, Gno chain,
// Go-to-market) over twelve live missions, two missions the director spawns
// while the demo runs, and a week of finished missions (see backfill.go).
// Every name, host and figure here is fictional.

// Events a step plays in the simulator.
const (
	RateLimit = "ratelimit" // HTTP 429s, exponential backoff, then success
	Die       = "die"       // the worker dies, its lease expires, another worker takes over
	GiveUp    = "giveup"    // every retry fails; the todo fails and is escalated
	Finding   = "finding"   // succeeds with a finding the director turns into a mission
)

// Personas are the simulated workers, by profile.
var Personas = []Persona{
	{"ada", "builder"}, {"bram", "builder"}, {"cleo", "reviewer"}, {"dov", "researcher"},
	{"esme", "operator"}, {"finn", "chain"}, {"gale", "writer"}, {"hugo", "auditor"},
}

// Persona is one simulated worker.
type Persona struct{ Name, Profile string }

func s(id, role string, sec int, prompt, result string, tools ...string) Step {
	return Step{ID: id, Role: role, Seconds: sec, Prompt: prompt, Result: result, Tools: tools}
}

func (st Step) after(deps ...string) Step   { st.DependsOn = deps; return st }
func (st Step) prio(p int) Step             { st.Priority = p; return st }
func (st Step) event(e string) Step         { st.Event = e; return st }
func (st Step) thinks(t string) Step        { st.Thought = t; return st }
func (st Step) learns(kv ...[2]string) Step { st.Learns = append(st.Learns, kv...); return st }
func input(id string, deps ...string) Step  { return Step{ID: id, DependsOn: deps} }
func kv(name, text string) [2]string        { return [2]string{name, text} }
func m(id, title, brief string, steps ...Step) Mission {
	return Mission{ID: id, Title: title, Brief: brief, Steps: steps}
}
func (mi Mission) mem(facts, rules [][2]string) Mission { mi.Facts, mi.Rules = facts, rules; return mi }

// Missions is the live set, in submission order.
var Missions = []Mission{
	// ---------------------------------------------------------------- Platform
	m("api-gateway", "Rate-limited API gateway", "Put every public endpoint behind one gateway with per-key quotas, retries and a shared error format.",
		s("design", "builder", 14, "Design the gateway: routing table, quota model and the error envelope.", "Design note committed: 14 routes, token-bucket quotas per API key, RFC 9457 error bodies.", "read internal/api/routes.go", "write docs/design/gateway.md").prio(3),
		s("design/router", "builder", 26, "Implement the router with per-route timeouts.", "Router merged: 14 routes, p99 overhead 0.4 ms in the micro-benchmark.", "edit gateway/router.go", "go test ./gateway/...", "go test -bench Router").after("design").prio(3),
		s("design/quotas", "builder", 30, "Implement token-bucket quotas keyed by API key.", "Quotas enforced: 600 req/min default, burst 50; 11 table tests pass.", "edit gateway/quota.go", "go test -run Quota ./gateway/...").after("design").prio(3),
		s("design/errors", "builder", 18, "Return one error envelope for every failure path.", "All 23 error paths return the shared envelope; golden files updated.", "grep -rn 'http.Error' gateway/", "edit gateway/errors.go", "go test ./gateway/...").after("design"),
		s("review-gateway", "reviewer", 20, "Review the router, quota and error changes together.", "Approved with 3 nits, all fixed: a missing timeout, a log level, one comment.", "git diff main...gateway", "go vet ./gateway/...").after("design/router", "design/quotas", "design/errors"),
		s("load-test", "operator", 32, "Load-test the gateway at 5k req/s for two minutes.", "5k req/s sustained, p50 3.1 ms, p99 11.8 ms, 0 errors; quota rejections exactly at the limit.", "loadgen -rate 5000 -duration 2m", "promql histogram_quantile(0.99, ...)").after("review-gateway").event(RateLimit),
		s("canary", "operator", 22, "Roll the gateway out to the canary pool and watch the error budget.", "Canary healthy for the soak window: error rate 0.02 %, budget burn 0.3x.", "deploy --pool canary gateway@v2.0.0-rc1", "watch slo gateway-availability").after("load-test"),
		s("publish-limits", "writer", 12, "Document the quotas and error envelope for API users.", "Rate-limit guide published with 4 examples and the error catalogue.", "write docs/api/limits.md").after("design/quotas", "design/errors"),
	).mem([][2]string{kv("gateway/bench", "go test -bench Router ./gateway/ is the latency baseline"), kv("quota/default", "600 requests per minute per key, burst 50")},
		[][2]string{kv("no-unbounded-retry", "Every retry has a budget and a backoff; none loops forever.")}),

	m("storage-migration", "Move sessions to the new storage engine", "Dual-write session state to the new engine, backfill history, verify, then cut reads over.",
		s("schema", "builder", 16, "Write the schema of the session tables for the new engine.", "Schema v4: 3 tables, 5 indexes, migration 0042 applied on staging.", "edit migrations/0042_sessions.sql", "migrate up --env staging").prio(2),
		s("schema/dual-write", "builder", 28, "Dual-write every session change to both engines behind a flag.", "Dual-write live on staging: 0 divergences over 40k writes.", "edit store/session.go", "go test ./store/...").after("schema").prio(2),
		s("schema/backfill", "builder", 44, "Backfill 1.2M historical sessions into the new engine in batches.", "1,204,331 sessions copied in 241 batches, checksums match per batch.", "backfill --batch 5000 --from 0", "checksum --table sessions").after("schema/dual-write").event(Die).
			thinks("Batches are idempotent by id range, so a new worker can resume from the last committed batch."),
		s("schema/verify", "reviewer", 20, "Compare a 1 % sample of sessions between the two engines.", "12,043 sessions compared, 0 mismatches.", "verify --sample 0.01").after("schema/backfill"),
		s("cutover-plan", "operator", 14, "Write the read cutover and rollback runbook.", "Runbook with 6 steps and a 2-minute rollback, reviewed.", "write runbooks/session-cutover.md").after("schema"),
		s("cutover", "operator", 24, "Cut reads over to the new engine for 10 % then 100 % of traffic.", "Reads on the new engine: p99 down from 38 ms to 21 ms.", "flag set session.read=new --percent 10", "flag set session.read=new --percent 100").after("schema/verify", "cutover-plan"),
		s("cutover/retire-old", "operator", 12, "Stop dual-writes and schedule the old tables for deletion in 14 days.", "Dual-write off; deletion job scheduled for day 14.", "flag set session.dualwrite=off").after("cutover"),
		s("cutover/postmortem-notes", "writer", 10, "Record what the migration taught us.", "Migration notes: 5 lessons, 2 follow-ups filed.", "write docs/notes/session-migration.md").after("cutover"),
	).mem([][2]string{kv("backfill/resume", "backfill --from N resumes at batch N; batches are idempotent"), kv("sessions/count", "1.2M historical sessions at the start of the migration")},
		[][2]string{kv("rollback-first", "Never cut over before the rollback is written and rehearsed.")}),

	m("security-audit", "Security audit of the session layer", "Threat-model the session layer, fuzz the token parser, and sign off only when every finding is fixed.",
		s("threat-model", "auditor", 18, "Threat-model the session layer: assets, entry points, trust boundaries.", "Threat model: 7 assets, 11 entry points, 4 high-risk flows.", "read store/session.go", "write security/threat-model.md").prio(2),
		s("threat-model/dependency-scan", "auditor", 14, "Scan the dependency tree for known vulnerabilities.", "142 modules scanned, 0 known vulnerabilities reachable.", "govulncheck ./...").after("threat-model"),
		s("threat-model/fuzz-tokens", "auditor", 30, "Fuzz the session token parser for two minutes.", "FINDING SEC-7 (high): a refreshed token is still accepted for 30 s after rotation, so a captured token can be replayed. Fix mission fix-token-replay spawned.", "go test -fuzz FuzzParseToken -fuzztime 2m ./auth/", "write security/findings/SEC-7.md").after("threat-model").event(Finding).
			thinks("The replay window looks like a cache TTL, not a parser bug; record it as a finding, not a crash."),
		s("threat-model/review-authz", "reviewer", 22, "Review every authorisation check on the session routes.", "19 handlers reviewed, all call authorize() before touching state.", "grep -rn 'authorize(' api/", "read api/session_handlers.go").after("threat-model"),
		s("report", "writer", 14, "Write the audit report with every finding and its severity.", "Audit report: 1 high (SEC-7), 2 low, 3 informational.", "write security/audit-v2.md").after("threat-model/fuzz-tokens", "threat-model/dependency-scan", "threat-model/review-authz"),
		input("sign-off", "report"),
		s("sign-off/close", "auditor", 8, "Close the audit once the fix mission is proven.", "Audit closed: SEC-7 fixed and verified by fix-token-replay.", "write security/audit-v2.md").after("sign-off"),
	).mem([][2]string{kv("auth/token-ttl", "Session tokens live 15 minutes; refresh rotates them")},
		[][2]string{kv("findings-block-signoff", "No sign-off while a high finding is open.")}),

	m("observability", "Tracing and SLO dashboards", "Trace every request end to end and alert on SLO burn, not on raw errors.",
		s("instrument", "builder", 22, "Add OpenTelemetry spans to the gateway, store and workers.", "Spans on 31 operations; trace context propagated across the queue.", "edit internal/trace/trace.go", "go test ./...").prio(1),
		s("instrument/sampling", "builder", 12, "Configure tail sampling: keep every error and 5 % of the rest.", "Tail sampling on: trace volume down 91 %, every error kept.", "edit deploy/collector.yaml").after("instrument"),
		s("slos", "operator", 16, "Define SLOs for availability and latency of the public API.", "3 SLOs: 99.9 % availability, p99 under 300 ms, 99.5 % job success.", "write slo/api.yaml"),
		s("slos/dashboards", "operator", 20, "Build the SLO dashboards with burn-rate panels.", "4 dashboards, 12 panels, burn rate over 1 h and 6 h windows.", "dashboards apply slo/").after("slos", "instrument"),
		s("slos/alerts", "operator", 16, "Alert on fast and slow SLO burn.", "2 alert rules per SLO; a synthetic burn paged in 2 minutes.", "alerts apply slo/alerts.yaml", "alerts test --synthetic").after("slos").event(RateLimit),
		s("runbook", "writer", 12, "Link every alert to a runbook section.", "6 alerts, 6 runbook sections, every link checked.", "write runbooks/slo.md").after("slos/alerts"),
		s("review-dashboards", "reviewer", 10, "Review the dashboards with the on-call rotation.", "Dashboards accepted; 2 panels renamed for clarity.", "open dashboards/slo-api").after("slos/dashboards", "runbook"),
	).mem([][2]string{kv("collector/config", "deploy/collector.yaml holds the sampling policy")},
		[][2]string{kv("page-on-burn", "Page on SLO burn rate, never on a single error.")}),

	// ---------------------------------------------------------------- Gno chain
	m("validator-research", "Research: validator set rotation", "Survey how validator sets rotate safely and recommend a design for our chain, with sources.",
		s("survey", "researcher", 22, "Survey published designs for validator set rotation.", "6 designs compared: epoch-based, stake-weighted, and 4 hybrids.", "search 'validator set rotation epoch'", "read notes/consensus-reading-list.md").prio(2).
			learns(kv("rotation/epochs", "Epoch-based rotation bounds churn to one change per epoch."), kv("rotation/unbonding", "An unbonding period longer than the evidence window prevents long-range attacks.")).
			thinks("Start broad, then narrow to designs that fit a BFT chain with instant finality."),
		s("survey/safety", "researcher", 26, "Analyse the safety argument of each design under one-third faults.", "4 of 6 designs keep safety with at most one third faulty power per epoch.", "read papers/bft-reconfiguration.pdf", "write research/safety-matrix.md").after("survey").
			learns(kv("rotation/one-third", "Safety holds if no more than one third of voting power changes per epoch.")),
		s("survey/liveness", "researcher", 24, "Analyse liveness during rotation: what stalls, for how long.", "Liveness risk only when more than 50 % of power rotates at once.", "simulate --validators 100 --rotate 0.5").after("survey").
			learns(kv("rotation/liveness", "Rotating more than half the power in one epoch can stall the chain.")),
		s("survey/prior-incidents", "researcher", 18, "Collect public post-mortems of rotation incidents.", "5 incidents found; 3 caused by rotating too much power at once.", "search 'validator rotation incident postmortem'").after("survey").
			learns(kv("incidents/cause", "3 of 5 public incidents came from oversized rotations.")),
		s("synthesis", "researcher", 20, "Synthesise a recommendation from the safety, liveness and incident notes.", "Recommendation: epoch rotation capped at 20 % of power, 21-day unbonding.", "write research/rotation-recommendation.md").after("survey/safety", "survey/liveness", "survey/prior-incidents").
			learns(kv("recommendation/cap", "Cap rotation at 20 % of voting power per epoch.")).thinks("Every claim in the recommendation cites a fact in mem; no fact, no claim."),
		s("synthesis/peer-review", "reviewer", 14, "Review the recommendation for unsupported claims.", "2 claims needed sources; both added.", "read research/rotation-recommendation.md").after("synthesis"),
		s("synthesis/brief", "writer", 10, "Write a one-page brief for the chain team.", "One-page brief shared with the chain team.", "write research/rotation-brief.md").after("synthesis/peer-review"),
	).mem([][2]string{kv("research/sources", "Cite a source for every claim in research/")},
		[][2]string{kv("facts-before-claims", "Record a fact in mem before the synthesis may rely on it."), kv("no-vendor-names", "Describe designs, not vendors.")}),

	m("realm-leases-v2", "Gno realm: on-chain leases v2", "A Gno realm that leases a todo to one worker at a time, with renewal, expiry by block height and events.",
		s("api", "chain", 14, "Draft the realm API: Acquire, Renew, Release, Expire and their events.", "Realm API drafted: 4 functions, 3 events, storage as an AVL tree keyed by todo.", "write realm/leases/leases.gno").prio(3),
		s("api/acquire", "chain", 22, "Implement Acquire with a single holder per todo.", "Acquire implemented; a second Acquire on a held todo fails with ErrHeld.", "edit realm/leases/acquire.gno", "gno test ./realm/leases").after("api").prio(3),
		s("api/renew-expire", "chain", 26, "Implement Renew and expiry after 100 blocks without renewal.", "Renew extends by 100 blocks; an expired lease can be acquired by anyone.", "edit realm/leases/renew.gno", "gno test ./realm/leases").after("api").prio(3).
			thinks("Expiry by block height, not wall time: validators may disagree on time."),
		s("api/events", "chain", 12, "Emit an event for every lease transition.", "LeaseAcquired, LeaseRenewed, LeaseReleased emitted with todo, holder and height.", "edit realm/leases/events.gno").after("api"),
		s("tests", "reviewer", 22, "Write table tests for acquire, renew, release and expiry races.", "18 tests, including 4 races over the same block; all pass.", "gno test -v ./realm/leases").after("api/acquire", "api/renew-expire", "api/events"),
		s("tests/review", "reviewer", 14, "Review the realm for reentrancy and storage growth.", "No reentrancy; storage freed on Release and on Expire.", "read realm/leases/*.gno").after("tests"),
		s("local-chain", "chain", 18, "Run the realm on a local chain and replay 1,000 lease transitions.", "1,000 transitions replayed at height 4,812 to 5,301; state matches the model.", "gnodev ./realm/leases", "replay fixtures/leases-1k.json").after("tests/review"),
		s("local-chain/docs", "writer", 10, "Document the realm API with examples.", "Realm README with 4 examples committed.", "write realm/leases/README.md").after("tests"),
	).mem([][2]string{kv("realm/path", "gno.land/r/demo/swarm/leases"), kv("lease/expiry", "A lease lapses after 100 blocks unless renewed.")},
		[][2]string{kv("testnet-only", "Deploy to a local or test network only, never to a public main chain.")}),

	m("gas-benchmarks", "Gas benchmarks for the lease realm", "Measure gas of every realm call under load and set a budget per call.",
		s("harness", "chain", 16, "Build a benchmark harness that drives the realm through the test RPC.", "Harness drives 4 call types at a configurable rate.", "write bench/harness.go").prio(1),
		s("harness/acquire-renew", "chain", 26, "Measure gas of Acquire and Renew at 50 calls per second.", "Acquire 41,200 gas, Renew 18,900 gas (p50), stable under load.", "bench -call acquire,renew -rate 50").after("harness").event(RateLimit).
			thinks("The public test RPC limits bursts; back off instead of hammering it."),
		s("harness/release-expire", "chain", 20, "Measure gas of Release and Expire.", "Release 12,400 gas, Expire 15,100 gas (p50).", "bench -call release,expire -rate 50").after("harness"),
		s("budget", "reviewer", 12, "Set a gas budget per call with 25 % headroom.", "Budgets: Acquire 52k, Renew 24k, Release 16k, Expire 19k.", "write bench/budget.yaml").after("harness/acquire-renew", "harness/release-expire"),
		s("budget/ci-gate", "builder", 14, "Fail CI when a call exceeds its gas budget.", "CI gate added; a synthetic regression failed the build as expected.", "edit .ci/gas.yaml").after("budget"),
		s("report", "writer", 10, "Publish the gas report.", "Gas report published with 4 charts.", "write bench/REPORT.md").after("budget"),
	).mem([][2]string{kv("rpc/limit", "The test RPC allows 60 calls per 10 s per key")},
		[][2]string{kv("respect-rpc-limits", "Back off on HTTP 429; never open a second key to dodge a limit.")}),

	m("testnet-deploy", "Deploy the lease realm to the test network", "Deploy the realm to the shared test network under an on-chain lease, prove it, and hand over.",
		input("upstream-ready"),
		s("upstream-ready/acquire-deploy-lease", "chain", 12, "Acquire the deploy lease for gno.land/r/demo/swarm/leases on the test network.", "Lease acquired by swarm-deployer at height 912,404 (tx 0x7c1e...a9f2), expires at 912,504.", "gnokey maketx call -func Acquire -args deploy/leases", "gnokey query vm/qeval Holder(\"deploy/leases\")").after("upstream-ready").prio(3),
		s("upstream-ready/acquire-deploy-lease/addpkg", "chain", 20, "Publish the realm package under the held lease.", "Package published at height 912,431 (tx 0x3b90...14de), 2.1 MB gas used.", "gnokey maketx addpkg -pkgpath gno.land/r/demo/swarm/leases").after("upstream-ready/acquire-deploy-lease").prio(3),
		s("upstream-ready/acquire-deploy-lease/renew", "chain", 8, "Renew the deploy lease while the smoke tests run.", "Lease renewed at height 912,470, now expires at 912,570.", "gnokey maketx call -func Renew -args deploy/leases").after("upstream-ready/acquire-deploy-lease/addpkg"),
		s("upstream-ready/acquire-deploy-lease/smoke", "chain", 18, "Run the smoke suite against the deployed realm.", "12 smoke calls succeeded; events indexed by the explorer.", "smoke --rpc https://rpc.testnet.example.org", "gnokey query vm/qeval Stats()").after("upstream-ready/acquire-deploy-lease/addpkg"),
		s("upstream-ready/acquire-deploy-lease/release", "chain", 8, "Release the deploy lease.", "Lease released at height 912,498 (tx 0x5d22...e0b7).", "gnokey maketx call -func Release -args deploy/leases").after("upstream-ready/acquire-deploy-lease/renew", "upstream-ready/acquire-deploy-lease/smoke"),
		s("handover", "writer", 10, "Write the handover note: realm path, heights, transactions.", "Handover note with 3 transactions and the smoke results.", "write deploy/testnet-handover.md").after("upstream-ready/acquire-deploy-lease/release"),
		s("handover/verify", "reviewer", 10, "Verify the handover note against the chain.", "All 3 transactions found on the explorer at the stated heights.", "explorer tx 0x7c1e...a9f2", "explorer tx 0x5d22...e0b7").after("handover"),
	).mem([][2]string{kv("testnet/rpc", "https://rpc.testnet.example.org"), kv("lease/deploy", "One deploy lease per realm path; 100-block expiry")},
		[][2]string{kv("hold-before-deploy", "Publish a package only while holding its deploy lease.")}),

	// ---------------------------------------------------------------- Go-to-market
	m("docs-portal", "Docs portal for v2", "Guides, API reference and migration notes for v2, on one site with every link checked.",
		s("outline", "writer", 12, "Draft the portal outline: start, concepts, guides, API, migration.", "Outline with 5 sections and 26 pages.", "write docs/outline.md").prio(1),
		s("outline/guides", "writer", 30, "Write the getting-started and concepts guides.", "8 guides with 6 runnable examples.", "write docs/guides/*.md", "go run ./examples/...").after("outline"),
		s("outline/api-reference", "builder", 22, "Generate the API reference from the OpenAPI document.", "Reference for 14 routes and 9 schemas.", "openapi render api/openapi.yaml").after("outline"),
		s("outline/migration", "writer", 20, "Write the v1 to v2 migration guide.", "Migration guide: 7 breaking changes, each with a before and after.", "git log v1.9.0..HEAD --oneline", "write docs/migrate-v2.md").after("outline"),
		s("build", "builder", 14, "Build the site and publish a preview.", "Preview published: 34 pages.", "make docs").after("outline/guides", "outline/api-reference", "outline/migration"),
		s("build/links", "reviewer", 10, "Check every link of the preview.", "418 links checked, 0 broken.", "linkcheck https://docs-preview.example.org").after("build"),
		s("build/review", "reviewer", 14, "Proofread the guides for tone and accuracy.", "26 pages proofread; 11 small fixes.", "read docs/guides/").after("build"),
	).mem([][2]string{kv("docs/style", "Second person, present tense, one idea per sentence")},
		[][2]string{kv("no-broken-links", "Never publish a build with a broken link.")}),

	m("release-pipeline", "Signed, reproducible v2 release", "Reproducible builds, signatures, an SBOM and mirrored downloads for v2.0.0.",
		s("pin", "builder", 12, "Pin the toolchain and every CI action to an exact version.", "Toolchain and 11 CI actions pinned.", "edit .ci/release.yaml").prio(2),
		s("pin/reproducible", "builder", 24, "Make two clean builds and compare checksums.", "Two clean builds are byte-identical for 6 targets.", "make release DRY_RUN=1", "sha256sum dist/*").after("pin"),
		s("pin/sbom", "builder", 14, "Generate the SBOM for every artifact.", "SBOM: 143 modules, 0 unknown licences.", "sbom generate dist/").after("pin"),
		s("sign", "operator", 14, "Sign the artifacts and verify each signature.", "6 artifacts signed and verified.", "sign dist/*", "verify dist/*.sig").after("pin/reproducible"),
		s("sign/upload-primary", "operator", 16, "Upload the signed artifacts to the primary download site.", "6 artifacts uploaded to downloads.example.org, checksums verified.", "upload --site downloads.example.org dist/").after("sign", "pin/sbom"),
		s("sign/upload-mirror", "operator", 18, "Upload the signed artifacts to the secondary mirror.", "", "upload --site mirror.example.org dist/").after("sign", "pin/sbom").event(GiveUp),
		s("announce-checksums", "writer", 8, "Publish the checksums and signature instructions.", "Checksums page published.", "write dist/CHECKSUMS.md").after("sign/upload-primary"),
		s("dry-run", "operator", 16, "Run the whole release in dry-run mode end to end.", "Dry run complete: 6 artifacts, SBOM, checksums, signatures.", "make release DRY_RUN=1").after("announce-checksums"),
	).mem([][2]string{kv("cmd/release", "make release DRY_RUN=1"), kv("go/toolchain", "go1.27.1, pinned")},
		[][2]string{kv("sign-before-publish", "Every artifact is signed and verified before it is published.")}),

	m("beta-feedback", "Beta feedback triage", "Export the beta feedback, cluster it, label duplicates and list what blocks v2.",
		s("export", "operator", 12, "Export the open beta feedback to feedback.json.", "312 feedback items exported.", "tracker export --label beta > feedback.json").prio(1),
		s("export/cluster", "researcher", 22, "Cluster the feedback by theme.", "9 themes; the top 3 cover 61 % of items.", "cluster feedback.json --k 9").after("export").
			learns(kv("beta/themes", "Top themes: onboarding, quota errors, slow first sync.")),
		s("export/label-duplicates", "operator", 26, "Label likely duplicates in the tracker.", "47 duplicates labelled in 5 batches.", "tracker label --batch 10").after("export").event(RateLimit),
		s("blockers", "reviewer", 16, "List the feedback that blocks v2, grouped by area.", "8 blockers: 3 onboarding, 3 quotas, 2 sync.", "read feedback.json").after("export/cluster", "export/label-duplicates"),
		s("blockers/assign", "operator", 10, "Assign each blocker to a mission or file it for v2.1.", "5 blockers linked to live missions, 3 filed for v2.1.", "tracker assign").after("blockers"),
		s("blockers/reply", "writer", 14, "Reply to the beta testers with what changes.", "Reply posted to 9 threads.", "write replies/beta-v2.md").after("blockers/assign"),
		s("digest", "writer", 10, "Write the weekly feedback digest.", "Digest sent: 312 items, 9 themes, 8 blockers.", "write digests/beta-week-48.md").after("export/cluster"),
	).mem([][2]string{kv("tracker/rate-limit", "The tracker allows 10 label updates per 10 s")},
		[][2]string{kv("no-close", "Label feedback; never close an item without a person.")}),

	m("launch-comms", "Launch announcement and changelog", "The v2.0 announcement, changelog and upgrade notice, released only after approval.",
		s("changelog", "writer", 18, "Write the v2.0 changelog from the merged changes.", "Changelog: 41 entries in 6 sections.", "git log v1.9.0..HEAD", "write CHANGELOG.md").prio(1),
		s("announcement", "writer", 20, "Draft the launch announcement.", "Announcement drafted: 600 words, 3 diagrams.", "write blog/v2-launch.md").after("changelog"),
		s("announcement/review", "reviewer", 12, "Review the announcement for accuracy against the changelog.", "4 claims checked against the changelog; 1 corrected.", "read blog/v2-launch.md").after("announcement"),
		input("approve-announcement", "announcement/review"),
		s("approve-announcement/publish", "writer", 10, "Publish the announcement and the changelog.", "Announcement and changelog published.", "publish blog/v2-launch.md").after("approve-announcement"),
		s("approve-announcement/notify", "operator", 10, "Send the upgrade notice to API key holders.", "Upgrade notice queued for 2,140 key holders.", "notify --audience api-keys --template v2-upgrade").after("approve-announcement").event(RateLimit),
	).mem([][2]string{kv("comms/embargo", "Nothing is published before the approval gate opens")},
		[][2]string{kv("approval-gate", "The announcement waits for a person's approval.")}),
}

// Spawned are the missions the director creates while the demo runs.
var Spawned = []Mission{
	m("fix-token-replay", "Fix: session token replay (SEC-7)", "Spawned by security-audit/threat-model/fuzz-tokens: revoke a token the moment it is rotated.",
		s("reproduce", "auditor", 12, "Reproduce SEC-7 with a failing test.", "TestRefreshRevokesOld fails: the old token is accepted for 30 s.", "write auth/replay_test.go", "go test -run TestRefreshRevokesOld ./auth/").prio(4),
		s("reproduce/fix", "builder", 20, "Revoke the old token on rotation and drop the 30 s cache.", "Old token rejected immediately after rotation; cache keyed by token generation.", "edit auth/refresh.go", "go test ./auth/...").after("reproduce").prio(4),
		s("reproduce/fix/review", "reviewer", 12, "Review the fix and its test.", "Approved: the fix is minimal and the test covers the race.", "git diff main...fix-sec-7").after("reproduce/fix").prio(4),
		s("reproduce/fix/refuzz", "auditor", 16, "Re-run the token fuzzer for two minutes.", "Fuzzer clean for 2 minutes, 3.1M executions; SEC-7 verified fixed.", "go test -fuzz FuzzParseToken -fuzztime 2m ./auth/").after("reproduce/fix/review").prio(4),
		s("backport", "builder", 12, "Backport the fix to the v1.9 branch.", "Backported to v1.9.4.", "git cherry-pick fix-sec-7").after("reproduce/fix/refuzz"),
	).mem([][2]string{kv("finding/SEC-7", "A rotated token stayed valid for 30 s; spawned from the security audit")},
		[][2]string{kv("test-first", "Reproduce a security finding with a failing test before fixing it.")}),
	m("escalation-mirror", "Escalation: release mirror unavailable", "Spawned when release-pipeline/sign/upload-mirror gave up: an operator acknowledges, then the upload moves to a standby mirror.",
		input("operator-ack"),
		s("operator-ack/switch-mirror", "operator", 14, "Point the release config at the standby mirror.", "Release config now uses mirror-b.example.org.", "edit .ci/release.yaml").after("operator-ack").prio(4),
		s("operator-ack/switch-mirror/reupload", "operator", 18, "Upload the signed artifacts to the standby mirror.", "6 artifacts uploaded to mirror-b.example.org, checksums verified.", "upload --site mirror-b.example.org dist/").after("operator-ack/switch-mirror").prio(4),
	).mem([][2]string{kv("mirror/standby", "mirror-b.example.org is the standby mirror")},
		[][2]string{kv("escalate-after-budget", "Escalate to a person when the retry budget is spent.")}),
}

// Gate is an input the director fills: after every listed mission (or
// mission/action) has succeeded and Delay seconds more have passed.
type Gate struct {
	Mission, Action string
	After           []string
	Delay           float64
	Text            string
}

// Gates are the scripted approvals and cross-mission links.
var Gates = []Gate{
	{"testnet-deploy", "upstream-ready", []string{"realm-leases-v2", "gas-benchmarks/budget"}, 3, "Upstream ready: realm-leases-v2 succeeded and the gas budget is set."},
	{"launch-comms", "approve-announcement", []string{"launch-comms/announcement/review"}, 45, "Approved by the release manager on duty after reading the reviewed draft."},
	{"security-audit", "sign-off", []string{"fix-token-replay/reproduce/fix/refuzz"}, 4, "Signed off: SEC-7 fixed and verified by mission fix-token-replay."},
	{"escalation-mirror", "operator-ack", nil, 20, "Acknowledged by the operator on duty: switch to the standby mirror."},
}

// Spawns create a spawned mission once a step has reached a state.
var Spawns = []struct{ When, State, Mission string }{
	{"security-audit/threat-model/fuzz-tokens", "succeeded", "fix-token-replay"},
	{"release-pipeline/sign/upload-mirror", "failed", "escalation-mirror"},
}

// Objectives is the programme graph. Mission objectives link missions;
// roadmap objectives aggregate their missions; the programme aggregates all.
var Objectives = []Objective{
	{ID: "BASE", Title: "Foundations shipped last week", Requires: []string{}, Missions: backfillIDs()},
	{ID: "PLAT-1", Title: "Rate-limited API gateway", Requires: []string{"BASE"}, Missions: []string{"api-gateway"}},
	{ID: "PLAT-2", Title: "Sessions on the new storage engine", Requires: []string{"BASE"}, Missions: []string{"storage-migration"}},
	{ID: "PLAT-3", Title: "Session layer audited", Requires: []string{"PLAT-2"}, Missions: []string{"security-audit", "fix-token-replay"}},
	{ID: "PLAT-4", Title: "Tracing and SLOs", Requires: []string{"PLAT-1"}, Missions: []string{"observability"}},
	{ID: "CHAIN-1", Title: "Validator rotation researched", Requires: []string{"BASE"}, Missions: []string{"validator-research"}},
	{ID: "CHAIN-2", Title: "Lease realm v2", Requires: []string{"BASE"}, Missions: []string{"realm-leases-v2"}},
	{ID: "CHAIN-3", Title: "Gas budget per call", Requires: []string{"CHAIN-2"}, Missions: []string{"gas-benchmarks"}},
	{ID: "CHAIN-4", Title: "Realm live on the test network", Requires: []string{"CHAIN-2", "CHAIN-3"}, Missions: []string{"testnet-deploy"}},
	{ID: "GTM-1", Title: "Docs portal", Requires: []string{"PLAT-1"}, Missions: []string{"docs-portal"}},
	{ID: "GTM-2", Title: "Signed release", Requires: []string{"BASE"}, Missions: []string{"release-pipeline", "escalation-mirror"}},
	{ID: "GTM-3", Title: "Beta feedback triaged", Requires: []string{"BASE"}, Missions: []string{"beta-feedback"}},
	{ID: "GTM-4", Title: "Launch announced", Requires: []string{"GTM-1", "GTM-2", "CHAIN-4", "PLAT-3"}, Missions: []string{"launch-comms"}},
	{ID: "ROADMAP-PLATFORM", Title: "Roadmap: Platform", Requires: []string{"PLAT-3", "PLAT-4"}, Missions: []string{"api-gateway", "storage-migration", "security-audit", "fix-token-replay", "observability"}},
	{ID: "ROADMAP-CHAIN", Title: "Roadmap: Gno chain", Requires: []string{"CHAIN-1", "CHAIN-4"}, Missions: []string{"validator-research", "realm-leases-v2", "gas-benchmarks", "testnet-deploy"}},
	{ID: "ROADMAP-GTM", Title: "Roadmap: Go-to-market", Requires: []string{"GTM-3", "GTM-4"}, Missions: []string{"docs-portal", "release-pipeline", "escalation-mirror", "beta-feedback", "launch-comms"}},
	{ID: "V2", Title: "Programme: v2.0 launch", Requires: []string{"ROADMAP-PLATFORM", "ROADMAP-CHAIN", "ROADMAP-GTM"}, Missions: liveIDs()},
}

// Roadmaps names the three roadmaps of the programme and their objectives.
var Roadmaps = map[string][]string{
	"ROADMAP-PLATFORM": {"PLAT-1", "PLAT-2", "PLAT-3", "PLAT-4"},
	"ROADMAP-CHAIN":    {"CHAIN-1", "CHAIN-2", "CHAIN-3", "CHAIN-4"},
	"ROADMAP-GTM":      {"GTM-1", "GTM-2", "GTM-3", "GTM-4"},
}

func liveIDs() []string {
	var ids []string
	for _, set := range [][]Mission{Missions, Spawned} {
		for _, mi := range set {
			ids = append(ids, mi.ID)
		}
	}
	return ids
}
