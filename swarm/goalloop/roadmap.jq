# Project one goal-loop replay into the Swarm roadmap v1alpha1 wire format.
# Usage: jq --slurpfile loop replay.json -f roadmap.jq base-roadmap.json
# A repeated fact is a no-op. A reused ID with different content is a conflict.
def add_rows($rows):
  reduce $rows[] as $row (.;
    [ .[] | select(.id == $row.id) ] as $existing
    | if $existing == [] then . + [$row]
      elif $existing == [$row] then .
      else error("conflicting graph row " + $row.id) end);

def action_row:
  {id: .action.id, title: .action.prompt.context.strategy.plan,
   mission_id: .action.prompt.context.scope.mission_id,
   goal_ids: [.action.prompt.context.scope.goal_id]};

def observation_row:
  .receipt.observation as $o
  | {id: $o.id, action_id: .action.id, recorded_at: $o.recorded_at,
     summary: ("\($o.metric) = \($o.value). " + .receipt.detail + " " + .revision.reason)}
    + (if $o.mem_cursor then {mem_cursor: $o.mem_cursor} else {} end);

def evidence_row($replay; $uri):
  .receipt.observation as $o
  | if (($o.evidence | test("^sha256:[0-9a-f]{64}$")) and
        ($replay.evidence | has($o.evidence))) then
      {id: ($o.id + "/evidence"), observation_id: $o.id,
       uri: ($uri + "#/evidence/" + $o.evidence), sha256: ($o.evidence | ltrimstr("sha256:"))}
    else error("unresolved content-addressed evidence for " + $o.id) end;

if ($loop | length) != 1 then error("expected one replay") else . end
| $loop[0] as $r
| $r.goal.scope as $scope
| ($ARGS.named.replay_uri // "replay.json") as $uri
| if .schema != "swarm.roadmap/v1alpha1" or $r.schema != "swarm.goal-loop.v1alpha1"
     or .id != $scope.roadmap_id
     or (any(.goals[]; .id == $scope.goal_id) | not)
     or (any(.missions[]; .id == $scope.mission_id and
          (.root_todo as $root | $scope.mem_frame == $root or ($scope.mem_frame | startswith($root + "/")))) | not)
     or (all($r.turns[]; .action.prompt.context.scope == $scope and .receipt.action_id == .action.id) | not)
  then error("incompatible roadmap, mission, goal or action binding") else . end
| .actions = ((.actions // []) | add_rows([$r.turns[] | action_row]))
| .observations = ((.observations // []) | add_rows([$r.turns[] | observation_row]))
| .evidence = ((.evidence // []) | add_rows([$r.turns[] | evidence_row($r; $uri)]))
