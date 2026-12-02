#!/bin/sh
# Check the goal-loop replay against the in-tree roadmap decoder and views.
# Run from the swarm/ module root: sh goalloop/verify-roadmap.sh
set -eu

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
base=roadmap/examples/release/roadmap.json

go run ./cmd/goalloop-replay -json > "$scratch/replay.json"
jq -e '
  ([.baseline.value, .turns[].receipt.observation.value] == [8,12,12,10]) and
  ([.turns[].revision.decision] == ["continue","switch_strategy","wait"]) and
  ([.turns[].action.prompt.origin.kind] == ["human","goal","goal"]) and
  ([.signals[].accepted] == [false,false,true,false]) and
  (.action_resources == {worker_runs:3,checks:48,model_calls:0}) and
  (.resources_after_parking == {worker_runs:0,checks:0,model_calls:0})
' "$scratch/replay.json" > /dev/null

jq --slurpfile loop "$scratch/replay.json" -f goalloop/roadmap.jq "$base" > "$scratch/merged.json"
jq --slurpfile loop "$scratch/replay.json" -f goalloop/roadmap.jq "$scratch/merged.json" > "$scratch/repeated.json"
cmp "$scratch/merged.json" "$scratch/repeated.json"

go run ./roadmap/examples/release "$scratch/merged.json" > "$scratch/views.json"
jq -e --slurpfile loop "$scratch/replay.json" '
  . as $views | $loop[0] as $replay
  | ($views.roadmap_id == $replay.goal.scope.roadmap_id)
    and all($replay.turns[];
      . as $turn
      | any($views.operations.observations[];
          .id == $turn.receipt.observation.id and .action_id == $turn.action.id
          and .evidence_ids == [($turn.receipt.observation.id + "/evidence")]))
' "$scratch/views.json" > /dev/null
echo 'Replay and projected evidence verified with the in-tree roadmap model'
