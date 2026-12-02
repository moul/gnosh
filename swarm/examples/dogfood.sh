#!/bin/sh
# dogfood.sh builds the project "Gnosh Swarm builds itself" through swarmctl,
# over swarmd's Unix socket: a note done outside the swarm, a target goal, a
# step between them, two intermediate goals with a few tasks each, a mission
# that runs, and a score recorded per version. Past events carry their real
# time with -at, so the timeline replays how the graph grew.
#
# Usage: examples/dogfood.sh SOCKET
#   SWARMCTL     swarmctl binary (default: swarmctl on PATH)
#   SWARM_GNOSH  swarm-gnosh driver: when set, the project runs real Gnosh
#                sessions (SWARM_GNOSH_ENGINE names that backend, default
#                gnosh-local); otherwise it stays on the daemon's driver.
set -eu
sock=${1:?usage: dogfood.sh SOCKET}
ctl=${SWARMCTL:-swarmctl}
p=dogfood
c() { "$ctl" -socket "$sock" -project "$p" "$@" >/dev/null; }

"$ctl" -socket "$sock" project create "$p" -title "Gnosh Swarm builds itself" >/dev/null
if [ -n "${SWARM_GNOSH:-}" ]; then
	"$ctl" -socket "$sock" project set-driver "$p" -driver "$SWARM_GNOSH" -engine-id "${SWARM_GNOSH_ENGINE:-gnosh-local}" >/dev/null
fi

# Where it starts and where it goes.
c note bootstrap -title "Bootstrap gnosh swarm v0" -state done -author "maintainers" \
	-body "Done outside the swarm: daemon, simulator and console, built by hand." -at 2026-11-20T09:00:00Z
c goal awesome -title "Make Gnosh Awesome" -body "The target: every other goal feeds it." -at 2026-11-20T09:05:00Z
c note step -title "Dogfood the swarm on its own roadmap" -author "maintainers" \
	-body "Track the swarm's own work as a project of the swarm." -depends bootstrap -at 2026-11-21T10:00:00Z

# Two intermediate goals, dependencies of the target.
c goal ux -title "Swarm UX and DevX are awesome" -depends step -at 2026-11-22T09:00:00Z
c goal tokens -title "Token efficiency and intelligence score" -depends step \
	-body "Score: useful results per thousand tokens, recorded by the version that produced it." -at 2026-11-22T09:10:00Z
c edge awesome ux -at 2026-11-22T09:20:00Z
c edge awesome tokens -at 2026-11-22T09:20:00Z

# Tasks under UX and DevX.
c note ux-switcher -title "Project switcher in the console header" -state done -at 2026-11-24T15:00:00Z
c note ux-timeline -title "Timeline replay of the project graph" -at 2026-11-25T11:00:00Z
c note ux-cli -title "swarmctl writes for notes, goals and scores" -state done -at 2026-11-26T16:30:00Z
for t in ux-switcher ux-timeline ux-cli; do c edge ux "$t"; done

# Tasks under token efficiency: two notes and a mission the driver runs.
c note tok-baseline -title "Measure a token baseline per mission" -state done -at 2026-11-27T10:00:00Z
c note tok-cache -title "Reuse mem reads across sessions" -at 2026-11-27T10:30:00Z
printf '%s' '{"actions":[{"id":"audit","kind":"gnosh","prompt":"List the three largest prompts of the swarm and propose a shorter wording for each.","retry":{"max_attempts":3,"backoff_seconds":5,"backoff_factor":2,"timeout_seconds":1800}}]}' |
	"$ctl" -socket "$sock" -project "$p" mission tok-audit >/dev/null
for t in tok-baseline tok-cache tok-audit; do c edge tokens "$t"; done

# The score over versions: two past ones, then this build's.
c score tokens 0.42 -metric "results per 1k tokens" -version v1.9.0 -at 2026-11-25T18:00:00Z
c score tokens 0.51 -metric "results per 1k tokens" -version v2.0.0-rc1 -at 2026-11-28T18:00:00Z
c score tokens 0.58 -metric "results per 1k tokens"

# A task finished outside the swarm, recorded now.
c state ux-timeline done
echo "project $p: $("$ctl" -socket "$sock" -project "$p" graph | tr ',' '\n' | grep -c '"kind":"node.added"') nodes added"
