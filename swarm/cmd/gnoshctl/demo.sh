#!/usr/bin/env bash
# Usage: bash demo.sh GNOSHCTL GNOSH SCRIPTMODEL
set -euo pipefail
ctl=$(realpath "$1")
engine=$(realpath "$2")
model=$(realpath "$3")
root=$(mktemp -d /tmp/gctl.XXXXXXXX)
project=$root/project
mkdir -p "$root/home/.config/gnosh" "$project" "$root/tmp"
umask 077
cd "$project"
runner=(env -i "PATH=$PATH" "HOME=$root/home" "TMPDIR=$root/tmp" "LANG=C.UTF-8" "GNOSHCTL_BIN=$engine" "GNOSHCTL_DIR=$root/ipc")
client() { "${runner[@]}" "$ctl" "$@"; }
gnosh() { "${runner[@]}" "$engine" "$@"; }
id= main_pid= small_pid= watcher=
cleanup() {
  result=$?
  trap - EXIT
  if [[ -n $id ]]; then gnosh stop "$id" >/dev/null 2>&1 || true; fi
  if [[ -n $watcher ]]; then wait "$watcher" || true; fi
  if [[ -n $main_pid ]]; then kill "$main_pid" 2>/dev/null || true; wait "$main_pid" || true; fi
  if [[ -n $small_pid ]]; then kill "$small_pid" 2>/dev/null || true; wait "$small_pid" || true; fi
  if [[ $result != 0 ]]; then
    echo "Demo failed. Isolated fixture kept at $root" >&2
  else
    rm -rf -- "$root"
  fi
  exit "$result"
}
trap cleanup EXIT
cat > "$root/turns.json" <<'JSON'
[
  {"text":"First JSON reply."},
  {"text":"Second JSON reply."},
  {"calls":[{"name":"gnovm_run","args":{"name":"mem","code":"mem.Todo(\"prepare the release\", \"check the notes\", \"build the package\")\nmem.Next()"}}]},
  {"calls":[{"name":"Write","args":{"file_path":"approved.txt","content":"approved by operator\n"}}]},
  {"calls":[{"name":"Write","args":{"file_path":"interrupted.txt","content":"should not be written\n"}}]},
  {"text":"Resumed with the same session."}
]
JSON
jq -n '[range(24)|{text:"prepare-release\ncheck-notes\nbuild-package"}]' > "$root/small.json"
"$model" "$root/turns.json" > "$root/model.addr" & main_pid=$!
"$model" "$root/small.json" > "$root/small.addr" & small_pid=$!
until [[ -s $root/model.addr && -s $root/small.addr ]]; do
  kill -0 "$main_pid" "$small_pid"; sleep .05
done
# SessionStart hands the location of the atomically replaced mem status to hooks.
jq -n --arg main "$(cat "$root/model.addr")" --arg small "$(cat "$root/small.addr")" \
  --arg hook 'printf "%s\n" "$GNOSH_MEM_STATUS" > "$HOME/mem-path"' \
  '{providers:{local:{type:"llamacpp",baseUrl:$main},small:{type:"llamacpp",baseUrl:$small}},model:"local/test-model",smallModel:"small/test-model",hooks:{SessionStart:[{hooks:[{type:"command",command:$hook}]}]}}' \
  > "$root/home/.config/gnosh/gnosh.json"
until_ok() {
  local end=$((SECONDS + 45))
  until "$@"; do
    if (( SECONDS >= end )); then echo "Timed out waiting for $1" >&2; return 1; fi
    sleep .15
  done
}
state() { gnosh agents --json --all --cwd "$PWD" | jq -er --arg id "$id" '.[]|select(.sessionId==$id)|.state'; }
in_state() { [[ $(state) == "$1" ]]; }
question_for() {
  client pending "$id" | jq -er --arg file "$1" \
    '.[]|select(.tool_name=="Write" and (.input_preview|fromjson|.file_path)==$file)|.ticket' > "$root/ticket"
}
cat <<'JSON' | client stream > "$root/foreground.jsonl"
{"type":"user","uuid":"10000000-0000-4000-8000-000000000001","message":{"role":"user","content":"First stream turn."}}
{"type":"user","uuid":"10000000-0000-4000-8000-000000000002","priority":"later","message":{"role":"user","content":"Second stream turn."}}
JSON
jq -es '
  [.[]|select(.isReplay==true)]|length==2' "$root/foreground.jsonl" >/dev/null
jq -es '
  [.[]|select(.type=="result")]|map([.user_message_uuid,.result,.is_error])==
  [["10000000-0000-4000-8000-000000000001","First JSON reply.",false],
   ["10000000-0000-4000-8000-000000000002","Second JSON reply.",false]]' "$root/foreground.jsonl" >/dev/null
echo 'stream: 2 user messages, 2 correlated results'
name="headless-demo"
id=$(client start "$name" "Prepare the release and write the two demo files.")
until_ok in_state blocked
# Drop a real log subscriber, then recover with a new controller process.
timeout 1 "${runner[@]}" "$ctl" events "$id" > "$root/first.jsonl" || [[ $? == 124 ]]
jq -es --arg id "$id" 'any(.[];.session_id==$id and .type=="system")' "$root/first.jsonl" >/dev/null
original=$id
unset id
id=$(client find "$name")
[[ $id == "$original" ]]
echo "reconnect: $id recovered by project and name; state=$(state)"
client events "$id" > "$root/live.jsonl" & watcher=$!
until_ok question_for approved.txt
first=$(cat "$root/ticket")
[[ ! -e approved.txt ]]
mem_file=$(cat "$root/home/mem-path")
jq -e '.generation!="" and .seq>0 and (.mem.goals|length)>0' "$mem_file" >/dev/null
goal=$(jq -er '.mem.goals[0].name' "$mem_file")
seq=$(jq -er '.seq' "$mem_file")
client mem show "$goal" > "$root/tree"
rg -F 'check the notes' "$root/tree" >/dev/null
rg -F 'build the package' "$root/tree" >/dev/null
rg -F 'held by session "headless-demo"' "$root/tree" >/dev/null
client mem log 1 > "$root/log"
rg -F "#$seq " "$root/log" >/dev/null
gen=$(jq -er '.generation' "$mem_file")
# Cross-check the read model against the committed entry while the run is waiting.
journal=$(dirname "$mem_file")/journal.jsonl
jq -es --arg gen "$gen" --argjson seq "$seq" --arg id "$id" --arg goal "$goal" '
  .[0].kind=="mem" and .[0].generation==$gen and .[-1].seq==$seq and
  any(.[-1].ops[];.kind=="set" and .field=="doing" and .new==$id and (.name|startswith($goal+"/")))' "$journal" >/dev/null
echo "mem: root=$goal seq=$seq generation=$gen"
cat "$root/tree"
client answer "$id" "$first" allow
until_ok question_for interrupted.txt
[[ $(cat approved.txt) == 'approved by operator' ]]
if client answer "$id" "$first" allow 2>/dev/null; then echo 'Consumed ticket accepted twice' >&2; exit 1; fi
echo 'permission: approved.txt was created; its ticket is consumed'
client stop "$id"
wait "$watcher"; watcher=
until_ok in_state stopped
[[ ! -e interrupted.txt ]]
jq -es --arg id "$id" 'all(.[];.session_id==$id) and any(.[];.type=="assistant")' "$root/live.jsonl" >/dev/null
echo "stop: state=stopped; interrupted.txt absent"
[[ $(client resume "$id" "Continue this same session.") == "$id" ]]
until_ok in_state done
[[ $(client find "$name") == "$id" ]]
client events "$id" > "$root/resumed.jsonl"
jq -es --arg id "$id" 'any(.[];.type=="result" and .session_id==$id and .is_error==false and .result=="Resumed with the same session.")' "$root/resumed.jsonl" >/dev/null
gnosh session show "$id" > "$root/transcript"
rg -F 'Prepare the release and write the two demo files.' "$root/transcript" >/dev/null
rg -F 'Continue this same session.' "$root/transcript" >/dev/null
echo "resume: same ID, both prompts in the transcript, successful result"
id=
