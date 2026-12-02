const assert = require("node:assert/strict");
const {spawn} = require("node:child_process");
const fs = require("node:fs/promises");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const {pathToFileURL} = require("node:url");
const {chromium} = require(process.env.PLAYWRIGHT_MODULE || "playwright");
const {once} = require("node:events");
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const workDir = process.env.SWARM_BROWSER_WORK || ".work";
const bin = name => path.resolve(workDir, name);
const shot = name => path.resolve(process.env.SWARM_UX_DIR || workDir, name+".png");

function socketRequest(socket, method, route, payload) {
  return new Promise((resolve,reject) => {
    const req=http.request({socketPath:socket,method,path:route,headers:{"Content-Type":"application/json"}}, res=>{
      res.setEncoding("utf8");
      let text="";
      res.on("data",chunk=>text+=chunk);
      res.on("end",()=>res.statusCode<300?resolve(JSON.parse(text)):reject(Error(text)));
    });
    req.on("error",reject);
    req.end(payload?JSON.stringify(payload):undefined);
  });
}
async function retry(check) {
  for(let i=0;i<100;i++){
    try {const result=await check();if(result)return result} catch {}
    await delay(50);
  }
  throw Error("Timed out waiting for a test process or session");
}

(async()=>{
  const state=await fs.mkdtemp(path.join(os.tmpdir(),"swarm-console-"));
  const socket=path.join(state,"swarm.sock"), children=[];
  let browser;
  function start(name,args,options={}){
    const child=spawn(bin(name),args,{stdio:["ignore","pipe","inherit"],...options});
    children.push(child);
    return child;
  }
  const startDaemon=()=>start("swarmd",["-state",state,"-driver",bin("swarmsim"),"-engine-id","console-test","-poll","40ms"],
    {env:{...process.env,SWARM_SIM_MANUAL:"1"}});
  async function stop(child){
    if(child.exitCode!==null||child.signalCode!==null)return;
    const exited=once(child,"exit");
    child.kill("SIGTERM");
    await exited;
  }
  try{
    browser=await chromium.launch();
    const page=await browser.newPage({viewport:{width:1440,height:960}});
    const errors=[];
    page.on("pageerror",error=>errors.push(String(error)));
    const visible = locator => locator.waitFor({state:"visible",timeout:10000});
    await fs.mkdir(path.dirname(shot("home")),{recursive:true});
    const demo=pathToFileURL(bin("demo.html")).href;
    async function menu(view,label){
      await view.locator(".more-nav summary").click();
      await view.locator(".more-nav").getByRole("link",{name:label,exact:true}).click();
    }
    const fitPhone=async view=>{
      assert.ok(await view.evaluate(()=>document.documentElement.scrollWidth<=390),"Overflow on "+view.url());
    };
    for(const device of ["desktop","phone"]){
      const phone=device==="phone";
      const view=await browser.newPage({viewport:phone?{width:390,height:844}:{width:1360,height:900},
        isMobile:phone,hasTouch:phone,colorScheme:phone?"dark":"light"});
      view.on("pageerror",error=>errors.push(String(error)));
      const capture=async name=>{
        if(phone)await fitPhone(view);
        await view.evaluate(()=>document.fonts.ready);
        await view.screenshot({path:shot(device+"-"+name),animations:"disabled"});
      };
      await view.goto(demo);
      await visible(view.getByRole("heading",{name:"Control room"}));
      assert.ok(await view.getByRole("button",{name:"Pause swarm"}).isDisabled());
      await capture("home");
      await view.locator("#nav").getByRole("link",{name:"Graph",exact:true}).click();
      await visible(view.locator("#map-svg"));
      await capture("programme");
      await view.locator('#map-world a[href="#/graph/%40roadmap"]').click();
      await visible(view.getByRole("heading",{name:"Qualification of the v2 release",exact:true}));
      await capture("roadmap");
      await view.locator('#map-world a[href="#/graph/MIS-02"]').click();
      await visible(view.getByRole("heading",{name:"Journal compatibility",exact:true}));
      await capture("mission");
      const scale=()=>view.locator("#map-scale").textContent();
      const fitted=await scale();
      await view.getByRole("button",{name:"Zoom in",exact:true}).click();
      assert.notEqual(await scale(),fitted);
      await view.keyboard.press("0");
      assert.equal(await scale(),fitted);
      const svg=view.locator("#map-svg"),box=await svg.boundingBox();
      const transform=()=>view.locator("#map-world").getAttribute("transform");
      const prior=await transform();
      if(phone){
        const cdp=await view.context().newCDPSession(view);
        const x=box.x+box.width/2,y=box.y+box.height/2;
        for(const [type,span] of [["touchStart",25],["touchMove",55],["touchEnd",0]]){
          const touchPoints=span?[{x:x-span,y,id:1},{x:x+span,y,id:2}]:[];
          await cdp.send("Input.dispatchTouchEvent",{type,touchPoints});
        }
        await cdp.detach();
        assert.notEqual(await scale(),fitted,"pinch zoom");
      }else{
        await view.mouse.move(box.x+22,box.y+80);
        await view.mouse.down();
        await view.mouse.move(box.x+65,box.y+100,{steps:4});
        await view.mouse.up();
        assert.notEqual(await transform(),prior,"pointer pan");
      }
      await view.getByRole("button",{name:"Fit",exact:true}).click();
      await view.keyboard.press("/");
      const search=view.getByRole("searchbox",{name:"Find a node"});
      await search.fill("Compare the readings");
      await search.press("Enter");
      await visible(view.locator("#node-panel"));
      await view.locator('#node-panel a[href$="/attempt/1"]').click();
      await visible(view.getByRole("heading",{name:"Attempt 1",exact:true}).first());
      await capture("node-panel");
      await visible(view.locator("#node-panel").getByText("Comparing the historical entries."));
      await view.keyboard.press("Escape");
      assert.ok(view.url().endsWith("/graph/MIS-02/verify"));
      await view.goto(demo+"#/timeline/30");
      await visible(view.getByRole("heading",{name:"Accept the manifest validator?"}));
      await capture("timeline");
      await view.getByRole("slider").focus();
      await view.getByRole("slider").press("Home");
      assert.ok(view.url().endsWith("/timeline/1"));
      await view.getByRole("button",{name:"Next event",exact:true}).first().click();
      await visible(view.getByRole("heading",{name:"Freeze the reference"}));
      await view.getByRole("link",{name:"Open in graph"}).click();
      await visible(view.getByRole("heading",{name:"Freeze the reference"}).first());
      await view.goto(demo+"#/graph/MIS-03/lint");
      await view.locator("#node-panel").getByRole("link",{name:"The internal linter is missing",exact:true}).first().click();
      await visible(view.locator("#node-panel").getByText(/acceptance runner has the manifest validator/));
      await view.close();
    }

    await page.goto(demo+"#/roadmap");
    // A completed parent must never hide a failed required child, even in
    // old feeds that omit the aggregate or recorded a stale aggregate.
    assert.deepEqual(await page.evaluate(()=>{
      const m={frames:new Map([["parent",{state:"done"}],["parent/child",{parent:"parent",state:"failed"}]]),runs:new Map(),decisions:new Map()};
      return [missionState(m),missionState({...m,state:"done"})];
    }),["failed","failed"]);
    // Existing entity links and the offline journal still work.
    await visible(page.getByRole("heading",{name:"Objective graph"}));
    assert.equal(await page.locator(".edges>path").count(),4);
    await page.locator('[data-objective="OBJ-02"]').click();
    await page.getByRole("link",{name:"Open the mission"}).click();
    await page.locator('[data-frame="rebuild"]').click();
    await visible(page.getByText("Why this action was dropped"));
    await page.locator('.trace-note a').click();
    await visible(page.locator('[data-evidence="OBS-07"]'));
    await page.getByRole("link",{name:"Prompt and run"}).click();
    await visible(page.getByText("In engineering/nested/verify",{exact:false}));
    await menu(page,"Fleet");
    await visible(page.getByText("Accept the manifest validator?"));
    assert.equal(await page.locator(".session-table tbody tr").count(),2);
    await page.getByRole("button",{name:"Next event"}).click();
    console.log("Chromium: home, five graph levels, pan/pinch, fit, search, output, cause links, timeline scrub and deep links; light desktop and dark phone");

    // A scoped HTTP intent reaches the socket only on the opt-in console.
    let daemon=startDaemon();
    await retry(()=>socketRequest(socket,"GET","/v1/health"));
    const preview=start("swarm-console",["-listen","127.0.0.1:0","-daemon-socket",socket],{env:{...process.env,SWARM_CONSOLE_CONTROL_STUB:"1"}});
    const [previewAddress]=await once(preview.stdout,"data");
    await page.goto(String(previewAddress).trim()+"/p/demo/");
    const pilot=()=>socketRequest(socket,"GET","/v1/p/demo/autopilot/status");
    await page.getByRole("button",{name:"Pause project"}).click();
    await retry(async()=>(await pilot()).mode==="paused");
    assert.equal((await socketRequest(socket,"GET","/v1/autopilot/status")).mode,"running");
    await page.getByRole("button",{name:"Resume project"}).click();
    await retry(async()=>(await pilot()).mode==="running");
    await stop(preview);
    for(const id of ["compatibility","acceptance"]){
      const actions=[{id:"verify",kind:"gnosh",prompt:"Check "+id}];
      if(id==="acceptance")actions.push({id:"validation",kind:"input"});
      await socketRequest(socket,"PUT","/v1/missions/"+id,{actions});
    }
    const current=()=>socketRequest(socket,"GET","/v1/missions");
    const running=await retry(async()=>{
      const rows=await current();
      return rows.length===2&&rows.every(m=>m.actions[0].status==="running")&&rows;
    });
    const readPid=async m=>fs.readFile(path.join(state,"projects","demo","control",m.id,m.actions[0].run_key,"pid"),"utf8");
    const pids=await Promise.all(running.map(readPid));
    const consoleProcess=start("swarm-console",["-listen","127.0.0.1:0","-daemon-socket",socket]);
    const [address]=await once(consoleProcess.stdout,"data");
    const url=String(address).trim()+"/p/demo";
    await page.goto(url+"/#/fleet");
    await visible(page.getByText("Live feed"));
    await visible(page.getByRole("heading",{name:"validation",exact:true}));
    const ids=await page.locator(".session-table .session-link").allTextContents();
    assert.equal(ids.length,2);
    await page.locator('.session-table .session-link[href*="/compatibility/"]').click();
    await visible(page.getByText("Check compatibility"));
    const runURL=page.url();
    await stop(daemon);
    await visible(page.getByText("Reconnecting…"));
    await visible(page.getByText("Check compatibility"));
    daemon=startDaemon();
    await retry(()=>socketRequest(socket,"GET","/v1/health"));
    await visible(page.getByText("Live feed"));
    assert.equal(page.url(),runURL);
    await menu(page,"Fleet");
    await visible(page.locator(".session-table .session-link").first());
    assert.deepEqual(await page.locator(".session-table .session-link").allTextContents(),ids);
    assert.deepEqual(await Promise.all(running.map(readPid)),pids);
    for(const m of running){
      await fs.writeFile(path.join(state,"projects","demo","control",m.id,m.actions[0].run_key,"release"),"");
    }
    await retry(async()=>(await current()).every(m=>m.actions[0].status==="succeeded"));
    await page.getByRole("button",{name:"All"}).click();
    await visible(page.locator(".session-table tbody tr").first().getByText("Done"));
    assert.equal(await page.locator(".session-table tbody tr").getByText("Done").count(),2);
    for(const id of ["compatibility","acceptance"]){
      await page.goto(url+"/#/mission/"+id+"/results");
      await visible(page.getByText("completed "+id+"/verify"));
      await page.getByRole("link",{name:/^Observations/}).click();
      await visible(page.getByText("No observation published."));
      await visible(page.getByText("Swarm actions · mem observations",{exact:false}));
    }
    await page.setViewportSize({width:390,height:844});
    for(const route of ["overview","graph","graph/acceptance","timeline","notes","replay","versions","roadmap","mission/acceptance","fleet","mem","history","log","metrics","doctor","todo/acceptance/verify","attempts","worker","session"]){
      await page.goto(url+"/#/"+route);
      await visible(page.locator("main h1"));
      await page.waitForFunction(()=>!Object.values(insight.busy).some(Boolean));
      await fitPhone(page);
      const overflow=await page.locator(".table-wrap,.chart-wrap,.graph-scroll").evaluateAll(els=>els.filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>el.className));
      assert.deepEqual(overflow,[],"Scrollable columns on "+route);
    }
    // Exercise the proxy-to-console hop. Each decision unlocks the next item.
    await socketRequest(socket,"PUT","/v1/missions/reviews",{actions:[
      {id:"review/first",kind:"gate",prompt:"Review the draft"},
      {id:"manual",kind:"human",prompt:"Record the result",depends_on:["review/first"]},
      {id:"review/final",kind:"gate",prompt:"Review the result",depends_on:["manual"]}
    ]});
    const roles=start("swarm-console",["-listen","127.0.0.1:0","-daemon-socket",socket,"-identity-header","X-Console-Identity"],
      {env:{...process.env,SWARM_CONSOLE_ADMINS:"ops",SWARM_CONSOLE_CONTROL_STUB:""}});
    const [roleAddress]=await once(roles.stdout,"data");
    await page.goto(String(roleAddress).trim()+"/p/demo/");
    await visible(page.getByText("read-only",{exact:true}));
    await visible(page.getByText("Review the draft",{exact:true}).first());
    assert.ok(await page.getByRole("button",{name:"Pause project"}).isDisabled());
    assert.equal(await page.locator("[data-decision],[data-intent=step]").count(),0);

    await page.setExtraHTTPHeaders({"X-Console-Identity":"ops"});
    await page.reload();
    await page.getByRole("button",{name:"Pause project"}).click();
    await retry(async()=>(await pilot()).mode==="paused");
    await page.getByRole("button",{name:"Step project"}).click();
    await retry(async()=>(await pilot()).mode==="step");
    await page.getByRole("button",{name:"Pause project"}).click();
    await page.getByRole("button",{name:"Resume project"}).click();
    await retry(async()=>(await pilot()).mode==="running");
    for(const [label,id] of [["Approve","review/first"],["Mark done","manual"],["Reject","review/final"]]){
      page.once("dialog",dialog=>dialog.accept("Checked "+id));
      const group=page.getByRole("group",{name:"reviews/"+id,exact:true});
      await group.getByRole("button",{name:label,exact:true}).click();
      await retry(async()=>{
        const {entries}=await socketRequest(socket,"GET","/v1/journal?mission=reviews");
        return entries.some(e=>e.action===id&&e.result==="Checked "+id);
      });
    }
    await fitPhone(page);
    assert.deepEqual(errors,[]);
    console.log("Roles: read-only viewer, admin pause/resume/step, gate approval and rejection, human completion");
    console.log("Daemon: two simultaneous missions, unavailable then reconnected, same session IDs and PIDs, each proof attached correctly");
  } finally {
    await browser?.close();
    await Promise.all(children.map(stop));
    await fs.rm(state,{recursive:true,force:true});
  }
})().catch(error=>{console.error(error);process.exitCode=1});
