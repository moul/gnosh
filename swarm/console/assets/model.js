"use strict";

const protocol = "swarm-console/1";
// The project is in the page URL, /p/<id>/; the console's routes for it are
// /console/v1/p/<id>/... (unscoped routes address the default project).
const PROJECT = (typeof location === "object" && /^\/p\/([^/]+)\//.exec(location.pathname) || [])[1] || "";
function apiURL(path) {
  if (!PROJECT || !path.startsWith("/console/v1/") || path.startsWith("/console/v1/projects")) return path;
  return "/console/v1/p/" + PROJECT + path.slice("/console/v1".length);
}
const states = {
  open: "To do", active: "In progress", done: "Done", blocked: "Blocked",
  waiting: "Waiting", dropped: "Dropped", failed: "Failed", unknown: "Unknown"
};

function newModel() {
  return {roadmap: {}, objectives: new Map(), missions: new Map(), events: [], source: "", cursor: 0, stream: ""};
}

function gateTitle(prompt,id,mission,missionID){
  const title=mission?.frames.get(id)?.title;
  return prompt?.trim()||(title!==id&&title)||mission?.title||missionID||id;
}

function applyEvent(model, event) {
  const {kind, id} = event;
  if (kind === "roadmap") model.roadmap = event;
  if (kind === "objective") model.objectives.set(id, event);
  if (kind === "mission") {
    model.missions.set(id, {...event, frames: new Map(), runs: new Map(), observations: new Map(),
      results: new Map(), decisions: new Map(), changes: [], events: []});
  }
  const mission = model.missions.get(event.mission);
  if (mission) {
    mission.events.push(event);
    switch (kind) {
      case "frame":
      case "plan.add":
        mission.frames.set(id, {...event});
        if (kind === "plan.add") mission.changes.push(event);
        break;
      case "frame.state":
      case "plan.drop": {
        const frame = mission.frames.get(id);
        if (frame) frame.state = kind === "plan.drop" ? "dropped" : event.state;
        if (kind === "plan.drop") mission.changes.push(event);
        break;
      }
      case "run.started":
        mission.runs.set(id, {...event, state: event.state || "active"});
        break;
      case "run.ended": {
        const run = mission.runs.get(id);
        if (run) run.state = event.state;
        break;
      }
      case "observation": mission.observations.set(id, event); break;
      case "result": mission.results.set(id, event); break;
      case "decision":
        if(["gate","human"].includes(mission.frames.get(event.frame)?.action_kind)){
          mission.decisions.set(id,{...event,title:gateTitle(event.detail,id,mission,mission.id)});
        }else mission.decisions.set(id,event);
        break;
      case "decision.resolved": mission.decisions.delete(id); break;
    }
  }
  model.events.push(event);
  model.cursor = event.seq;
}

function applyBatch(current, batch) {
  if (batch.protocol !== protocol || typeof batch.stream !== "string" ||
      !Number.isSafeInteger(batch.cursor) || !Array.isArray(batch.events)) throw Error("Incompatible feed contract");
  if (!batch.reset && current.stream && batch.stream !== current.stream) throw Error("The stream changed");
  const start = batch.reset ? 0 : current.cursor;
  const incoming = batch.events.filter(e => e.seq > start);
  let next = start;
  for (const e of incoming) {
    if (e.seq !== ++next || typeof e.kind !== "string" || typeof e.id !== "string") throw Error("Incomplete resume sequence");
  }
  if (next !== batch.cursor) throw Error("Inconsistent cursor");
  const model = batch.reset ? newModel() : current;
  model.source = batch.source;
  model.stream = batch.stream;
  incoming.forEach(e => applyEvent(model, e));
  return model;
}

function missionState(m) {
  if (!m) return "unknown";
  // Slash-separated daemon IDs form a display tree. A finished parent
  // action can still have pending descendants, so use the mission status.
  const frames = [...m.frames.values()];
  if (m.state === "done" && frames.some(f => f.state === "failed")) return "failed";
  if (m.state) return m.state === "open" && m.decisions.size ? "waiting" : m.state;
  if ([...m.runs.values()].some(r => r.state === "active")) return "active";
  if (m.decisions.size) return "waiting";
  if (frames.some(f => f.state === "failed")) return "failed";
  if (frames.length && frames.every(f => f.state === "done" || f.state === "dropped")) {
    return frames.every(f => f.state === "dropped") ? "dropped" : "done";
  }
  for (const state of ["blocked", "waiting", "active", "open"]) if (frames.some(f => f.state === state)) return state;
  return "unknown";
}

function objectiveState(o) {
  const members = (o.missions || []).map(id => missionState(model.missions.get(id)));
  if (members.includes("active")) return "active";
  if (members.length && members.every(s => s === "done")) return "done";
  if (members.includes("failed")) return "failed";
  if ((o.requires || []).some(key => {
    const parent = model.objectives.get(key);
    return !parent || !(parent.missions || []).length || parent.missions.some(id => missionState(model.missions.get(id)) !== "done");
  })) return "blocked";
  return members.find(s => s !== "done") || "unknown";
}

const allRuns = () => [...model.missions.values()].flatMap(m => [...m.runs.values()].map(run => ({m,run})));
const activeRuns = () => allRuns().filter(({run}) => run.state === "active");
const decisions = () => [...model.missions.values()].flatMap(m => [...m.decisions.values()].map(d => ({m,d})));
const entries = m => [...m.values()];
