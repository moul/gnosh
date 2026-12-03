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

async function checkGroupedProgramme(page,demo){
  await page.goto(demo+"#/graph");
  await page.evaluate(()=>{
    const ids=Array.from({length:39},(_,i)=>"mission-"+i);
    const events=[
      {kind:"roadmap",id:"plan",title:"Release plan"},
      {kind:"objective",id:"first",title:"First goal",missions:ids.slice(0,20)},
      {kind:"objective",id:"second",title:"Second goal",missions:ids.slice(19,-1)},
      ...ids.map(id=>({kind:"mission",id,title:id,state:"open"})),
      {kind:"frame",mission:ids[0],id:"build",state:"done"},
      {kind:"frame",mission:ids[0],id:"build/test",parent:"build",state:"active"},
      {kind:"frame",mission:ids[0],id:"review",action_kind:"gate",title:"Check the artifact",prompt:" ",state:"open"},
      {kind:"frame",mission:ids[0],id:"signoff",action_kind:"gate",title:"Sign off",prompt:"Approve release?",state:"open"}
    ];
    model=applyBatch(model,{protocol,stream:"grouped",source:"offline",reset:true,cursor:events.length,
      events:events.map((e,i)=>({...e,seq:i+1}))});
    render();
  });
  const nodes=page.locator("#map-world .map-node"),missions=page.locator('#map-world [data-kind="Mission"]');
  const first=page.locator('#map-world a[href$="/first"]');
  assert.equal(await nodes.count(),3);
  assert.deepEqual(await nodes.locator(".mission-count").allTextContents(),["20 missions","19 missions"]);
  const box=await first.boundingBox();
  await page.mouse.move(box.x+box.width/2,box.y+box.height/2);
  await page.mouse.wheel(0,-120);
  await page.mouse.wheel(0,-120);
  await page.waitForURL(/\/first$/);
  const member=page.locator('#map-world a[href="#/graph/mission-0"]');
  await member.waitFor();
  assert.equal(await missions.count(),20);
  assert.match(await member.getAttribute("aria-label"),/Running/);
  await member.click();
  await page.getByRole("heading",{name:"mission-0",exact:true}).waitFor();
  assert.deepEqual(await page.locator('#map-world [data-kind="Gate"] .node-title').allTextContents(),["Check the artifact","Approve release?"]);
  await page.locator('.map-crumbs a[href="#/graph"]').click();
  await page.getByRole("button",{name:"Fit",exact:true}).click();
  assert.equal(await missions.count(),0);
  await page.locator('#map-world [data-kind="Roadmap"]').click();
  await page.getByRole("heading",{name:"Release plan",exact:true}).waitFor();
  assert.deepEqual(await missions.locator(".node-title").allTextContents(),["mission-38"]);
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
      if(await view.locator("#nav-open").isVisible())await view.locator("#nav-open").click();
      await view.locator("#nav").getByRole("link",{name:label,exact:true}).click();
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
      await visible(view.getByRole("heading",{name:"Swarm live"}));
      if(phone){
        assert.ok(await view.locator("#sidebar").isHidden());
        await view.locator("#nav-open").click();
      }
      const links=view.locator("#nav a");
      assert.deepEqual(await links.evaluateAll(els=>els.map(a=>a.getAttribute("aria-label"))),
        ["Home","Live","Graph","Timeline","Graph replay","Objectives","Goals","Missions","Notes","Runs","Fleet","Workers","Sessions","Memory","Versions","History","Log","Metrics","Doctor"]);
      assert.equal(await view.locator('#nav a[aria-current="page"]').getAttribute("aria-label"),"Live");
      if(phone){
        await capture("drawer");
        await view.keyboard.press("Escape");
        assert.ok(await view.locator("#sidebar").isHidden());
      }else{
        await view.getByRole("button",{name:"Collapse sidebar"}).click();
        assert.ok(await links.first().locator("span").isHidden());
        await view.getByRole("button",{name:"Expand sidebar"}).click();
      }
      await capture("live");
      if(phone)await view.emulateMedia({reducedMotion:"reduce"});
      const card=view.locator('.live-card[data-run-key="RUN-18"]');
      const transcript=await card.locator(".mini-transcript").innerText();
      await view.locator("#advance").click();
      assert.notEqual(await card.locator(".mini-transcript").innerText(),transcript);
      if(phone)assert.equal(await view.locator(".live-card").evaluateAll(els=>els.flatMap(el=>el.getAnimations()).length),0);
      await view.locator("#live-scrub").focus();
      await view.keyboard.press("ArrowLeft");
      const offset=await view.locator("#live-scrub").inputValue();
      assert.ok(Number(offset)<Number(await view.locator("#live-scrub").getAttribute("max")));
      await card.click();
      await visible(view.locator(".run-page .run-stream"));
      assert.ok(await view.locator("#sidebar").isHidden());
      assert.ok(view.url().endsWith("/run/RUN-18"));
      await capture("run");
      await view.getByRole("link",{name:"Shell",exact:true}).click();
      await view.keyboard.press("Escape");
      await visible(card);
      assert.equal(await view.locator("#live-scrub").inputValue(),offset);
      await card.click();
      await view.goBack();
      await visible(card);
      await view.locator("#live-follow").click();
      await menu(view,"Home");
      await view.reload();
      await visible(view.getByRole("heading",{name:"Control room"}));
      assert.ok(await view.getByRole("button",{name:"Pause swarm"}).isDisabled());
      await capture("home");
      await menu(view,"Graph");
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
      const centre=()=>view.locator("#map-world").evaluate(world=>{
        const b=world.ownerSVGElement.getBoundingClientRect();
        const p=new DOMPoint((Math.max(0,b.left)+Math.min(innerWidth,b.right))/2,
          (Math.max(0,b.top)+Math.min(innerHeight,b.bottom))/2).matrixTransform(world.getScreenCTM().inverse());
        return [p.x,p.y];
      });
      // Keep the zoom buttons visible while clipping the top of the stage.
      await view.locator("#map-svg").evaluate(svg=>window.scrollBy(0,svg.getBoundingClientRect().top+42));
      const anchor=await centre();
      for(const name of ["Zoom in","Zoom out"]){
        await view.getByRole("button",{name,exact:true}).click();
        const point=await centre();
        assert.ok(point.every((v,i)=>Math.abs(v-anchor[i])<.01),name+" drifted from the visible centre");
        if(name==="Zoom in")assert.notEqual(await scale(),fitted);
      }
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
      assert.equal(await view.locator("#time-scrub").inputValue(),"29");
      await capture("timeline");
      await view.getByRole("slider").focus();
      await view.getByRole("slider").press("Home");
      assert.ok(view.url().endsWith("/timeline/1"));
      await view.getByRole("button",{name:"Next event",exact:true}).first().click();
      await visible(view.getByRole("heading",{name:"Freeze the reference"}));
      assert.equal(await view.locator("#time-scrub").inputValue(),"1");
      await view.getByRole("link",{name:"Open in graph"}).click();
      await visible(view.getByRole("heading",{name:"Freeze the reference"}).first());
      await view.goto(demo+"#/graph/MIS-03/lint");
      await view.locator("#node-panel").getByRole("link",{name:"The internal linter is missing",exact:true}).first().click();
      await visible(view.locator("#node-panel").getByText(/acceptance runner has the manifest validator/));
      await view.close();
    }

    await page.goto(demo);
    const waitingKey=await page.evaluate(()=>{
      const {m,run}=activeRuns()[0];
      const at=model.events.at(-1).at;
      applyEvent(model,{...run,seq:model.cursor+1,state:"waiting"});
      applyEvent(model,{kind:"frame.state",mission:m.id,id:run.frame,seq:model.cursor+1,at,state:"waiting"});
      render();
      return run.id;
    });
    const waitingCard=page.locator(`#lane-gate [data-run-key="${waitingKey}"]`);
    await visible(waitingCard.getByText("Needs input",{exact:true}));
    assert.equal(await page.locator(`.live-lane [data-run-key="${waitingKey}"]`).count(),1);
    await waitingCard.click();
    await visible(page.locator(".run-page .chip.waiting"));

    await checkGroupedProgramme(page,demo);
    await page.reload();
    await page.goto(demo+"#/roadmap");
    for(const [recorded,todos,want] of [
      [undefined,["done","failed"],"failed"], ["done",["done","failed"],"failed"],
      ["open",["failed","active"],"active"], ["open",["done","done"],"done"],
      ["open",["done","dropped"],"done"], ["open",["dropped"],"dropped"],
      ["open",["open","waiting"],"waiting"], ["open",["done","blocked"],"blocked"],
      ["open",["open"],"open"], ["done",[],"done"]
    ]){
      const actual=await page.evaluate(([state,todos])=>missionState({
        state,frames:new Map(todos.map((state,i)=>[i?"parent/child":"parent",{state}])),runs:new Map(),decisions:new Map()
      }),[recorded,todos]);
      assert.equal(actual,want,`Mission ${recorded} with todos ${todos}`);
    }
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

    await page.goto(demo+"#/run/RUN-17/shell");
    await visible(page.locator(".run-page").getByText("Bash",{exact:true}));
    await page.getByRole("link",{name:"Memory",exact:true}).last().click();
    await visible(page.locator(".run-memory-part ol").first());
    // A backfilled demo run has the same on-disk conversation as a live
    // scripted worker, including file changes, shell results and earlier stacks.
    const seeded=start("swarm-console",["-listen","127.0.0.1:0","-data",path.join(state,"seeded"),"-seed-demo","-demo-speed","4"]);
    const [seedAddress]=await once(seeded.stdout,"data");
    const seedRoot=new URL(String(seedAddress).trim());
    const seedAPI=new URL("/console/v1/p/demo/attempts?mission=ci-cache&action=build-a",seedRoot);
    const seedAttempts=await (await page.request.get(seedAPI.href)).json();
    const sample=seedAttempts.attempts[0].run_key;
    const sampleURL=new URL("/p/demo/#/run/"+sample,seedRoot).href;
    await page.goto(sampleURL);
    await visible(page.locator(".run-diff .add").first());
    await visible(page.getByText("Simulated session",{exact:true}));
    await page.getByRole("link",{name:"Shell",exact:true}).click();
    await visible(page.getByRole("heading",{name:"Shell",exact:true}));
    await visible(page.locator(".run-page").getByText("Exit 0",{exact:true}));
    await visible(page.locator(".run-page").getByText("stdout",{exact:true}));
    assert.equal(await page.locator(".run-stream .run-event").count(),2);
    await page.getByRole("link",{name:"Memory",exact:true}).last().click();
    const picker=page.locator("#run-memory-point");
    await visible(picker);
    await picker.selectOption({index:1});
    await page.waitForURL(u=>/\/memory\/\d+$/.test(u.hash));
    await visible(page.locator(".run-memory-part ol li").first());
    await page.goto(new URL("/p/demo/#/live",seedRoot).href);
    const working=page.locator('.lane-running a[data-run-key]:has(.mini-transcript b)');
    await visible(working.first());
    const moving=await working.evaluateAll(els=>els.map(el=>el.dataset.runKey));
    await page.waitForFunction(keys=>[...document.querySelectorAll('.live-recent [data-run-key]')].some(card=>keys.includes(card.dataset.runKey)),moving,{timeout:60000});
    await page.locator("#live-span").selectOption("1");
    await page.screenshot({path:shot("seeded-live"),animations:"disabled"});
    await stop(seeded);
    // A scoped HTTP intent reaches the socket only on the opt-in console.
    let daemon=startDaemon();
    await retry(()=>socketRequest(socket,"GET","/v1/health"));
    const preview=start("swarm-console",["-listen","127.0.0.1:0","-daemon-socket",socket],{env:{...process.env,SWARM_CONSOLE_CONTROL_STUB:"1"}});
    const [previewAddress]=await once(preview.stdout,"data");
    await page.goto(String(previewAddress).trim()+"/p/demo/#/live");
    const pilot=()=>socketRequest(socket,"GET","/v1/p/demo/autopilot/status");
    await page.getByRole("button",{name:"Pause project"}).click();
    await retry(async()=>(await pilot()).mode==="paused");
    assert.equal((await socketRequest(socket,"GET","/v1/autopilot/status")).mode,"running");
    await page.getByRole("button",{name:"Resume project"}).click();
    await retry(async()=>(await pilot()).mode==="running");
    await stop(preview);
    for(const id of ["compatibility","acceptance"]){
      const actions=[{id:"verify",kind:"gnosh",prompt:"Check "+id+(id==="acceptance"?" group/task#7":"")}];
      if(id==="compatibility")actions.push({id:"check/report",kind:"gate",depends_on:["verify"]});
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
    await page.goto(url+"/#/live");
    const watchedRun=page.locator('.lane-running .live-card').filter({hasText:"Check acceptance [ref]"});
    await visible(watchedRun);
    assert.ok(!(await watchedRun.innerText()).includes("group/task#7"));
    assert.equal(await page.locator("main [data-intent]").count(),0);
    await watchedRun.click();
    await visible(page.locator(".run-stream").getByText("Check acceptance [ref]",{exact:true}));
    await page.keyboard.press("Escape");
    await visible(watchedRun);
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
    const keyOf=id=>running.find(m=>m.id===id).actions[0].run_key;
    const runHash="#/run/"+keyOf("compatibility");
    await page.locator('.run-link[href="'+runHash+'"]').click();
    await visible(page.getByRole("heading",{name:"Conversation",exact:true}));
    await visible(page.locator(".run-stream").getByText("Task prompt",{exact:true}));
    await visible(page.locator(".run-stream").getByText("Check compatibility",{exact:true}));
    assert.equal(await page.locator(".run-actions button").count(),0);
    for(const m of running){
      await fs.writeFile(path.join(state,"projects","demo","control",m.id,m.actions[0].run_key,"release"),"");
    }
    await retry(async()=>(await current()).every(m=>m.actions[0].status==="succeeded"));
    await visible(page.locator(".run-stream").getByText("Final report",{exact:true}));
    await page.getByRole("link",{name:"Shell",exact:true}).click();
    await visible(page.getByText("No shell commands ran."));
    await page.getByRole("link",{name:"Memory",exact:true}).last().click();
    await visible(page.getByText("The stack is empty."));
    await page.setViewportSize({width:390,height:844});
    await fitPhone(page);
    const adjacent=page.locator('a[data-run-nav^="timeline-"]');
    const direction=await adjacent.getAttribute("data-run-nav");
    await adjacent.click();
    await page.waitForURL(u=>u.hash.includes(keyOf("acceptance")));
    const back=direction==="timeline-next"?"prev":"next";
    await visible(page.locator(`a[data-run-nav="timeline-${back}"][href^="${runHash}"]`));
    await page.keyboard.press(back==="prev"?"k":"j");
    await page.waitForURL(u=>u.hash.startsWith(runHash));
    await page.keyboard.press("Escape");
    await page.waitForURL(u=>u.hash==="#/fleet");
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
    const withUsage=async route=>{
      const response=await route.fetch(),data=await response.json();
      data.attempts.forEach(a=>a.usage={tokens:1234});
      await route.fulfill({response,json:data});
    };
    await page.route("**/exec/acceptance/verify",withUsage);
    await page.goto(url+"/#/todo/acceptance/verify");
    await visible(page.locator(".att-meta").getByText("Tokens 1,234",{exact:true}));
    const policy=page.locator("section.panel").filter({has:page.getByRole("heading",{name:"Retry policy"})});
    await visible(policy.getByText("1 attempt used",{exact:true}));
    assert.doesNotMatch(await policy.innerText(),/left|Next retry/i);
    await page.route("**/attempts?*",withUsage);
    await page.goto(url+"/#/graph/acceptance/verify/attempt/1");
    await visible(page.locator("#node-panel dd").filter({hasText:"1,234"}));
    await page.unroute("**/attempts?*",withUsage);
    await page.goto(url+"/#/versions");
    await visible(page.locator("tbody tr td:last-child").filter({hasText:"n/a"}).first());
    await page.setViewportSize({width:390,height:844});
    for(const route of ["live","overview","graph","graph/acceptance","timeline","notes","replay","versions","roadmap","mission/acceptance","fleet","mem","history","log","metrics","doctor","todo/acceptance/verify","attempts","worker","session"]){
      await page.goto(url+"/#/"+route);
      await visible(page.locator("main h1"));
      await page.waitForFunction(()=>!Object.values(insight.busy).some(Boolean));
      await fitPhone(page);
      const overflow=await page.locator(".table-wrap,.chart-wrap,.graph-scroll").evaluateAll(els=>els.filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>el.className));
      assert.deepEqual(overflow,[],"Scrollable columns on "+route);
    }
    // Exercise the proxy-to-console hop. Each decision unlocks the next item.
    await socketRequest(socket,"PUT","/v1/missions/reviews",{actions:[
      {id:"review/first",kind:"gate"},
      {id:"manual",kind:"human",prompt:"Record the result",depends_on:["review/first"]},
      {id:"review/final",kind:"gate",prompt:"Review the result",depends_on:["manual"]}
    ]});
    const roles=start("swarm-console",["-listen","127.0.0.1:0","-daemon-socket",socket,"-identity-header","X-Console-Identity"],
      {env:{...process.env,SWARM_CONSOLE_ADMINS:"ops",SWARM_CONSOLE_CONTROL_STUB:""}});
    const [roleAddress]=await once(roles.stdout,"data");
    await page.goto(String(roleAddress).trim()+"/p/demo/#/overview");
    await visible(page.getByText("read-only",{exact:true}));
    await visible(page.locator('.gate-row strong').getByText("reviews",{exact:true}));
    await page.locator(".gate-row").filter({hasText:"reviews"}).first().click();
    await visible(page.locator("#node-panel h2").getByText("reviews",{exact:true}));
    await page.goto(String(roleAddress).trim()+"/p/demo/#/overview");
    const controls=page.locator("[data-decision],[data-intent]");
    assert.equal(await controls.count(),0);
    await socketRequest(socket,"POST","/v1/p/demo/autopilot/pause",{});
    await visible(page.locator(".status-main strong").getByText("Paused",{exact:true}));
    assert.equal(await controls.count(),0);

    const root=String(roleAddress).trim();
    const prefix="/v1/p/field";
    await socketRequest(socket,"PUT","/v1/projects/field",{title:"Field work"});
    const put=(route,body)=>socketRequest(socket,"PUT",prefix+route,body);
    const post=(route,body)=>socketRequest(socket,"POST",prefix+route,body);
    const external=new URL("/source-record",root).href;
    const refs=["group/repo#123","@author-handle","d-20000101-abc123",external,["build","example","invalid"].join("."),"tool-kit#42","group/widgets"];
    const noteTitle="Collected evidence "+refs.join(" "),publicTitle="Collected evidence [ref] [author] [source] [link] [link] [ref] [repo]";
    const body="See "+external+" for "+refs[0]+" from "+refs[1]+".",publicBody="See [link] for [ref] from [author].";
    await put("/nodes/"+refs[2],{kind:"note",title:noteTitle,body,author:refs[1],links:[...refs,"#/timeline/"+refs[2],"#/timeline/1"]});
    await put("/missions/measure",{actions:[{id:"inspection",kind:"input"}]});
    await put("/nodes/quality",{kind:"goal",title:"Quality",depends_on:["measure",refs[2]]});
    await post("/autopilot/limits",{per_day:{tokens:10000},per_mission:{tokens:2500}});
    const at="2026-01-01T10:00:00Z";
    const versionPrefix="swarm-gnosh "+"e22f".repeat(8);
    const versions=[
      {version:"v1",label:/^v1$/},
      {version:versionPrefix+"e22fea4",label:/^….*e22fea4$/},
      {version:versionPrefix+"e22fea5",label:/^….*e22fea5$/}
    ];
    for(const [i,{version}] of versions.entries())await post("/goals/quality/scores",{version,value:i+1,at});
    await post("/goals/quality/scores",{version:"v1",value:4,at});
    const field=root+"/p/field/#/";
    await page.goto(field+"overview");
    await visible(page.getByText("0 / 10,000",{exact:true}));
    await visible(page.getByText("2,500",{exact:true}));
    await page.goto(field+"graph");
    const member=page.locator('#map-world a[href="#/graph/measure"]');
    await visible(member);
    await page.locator('#map-world a[href="#/graph/%40project/quality"]').click();
    await member.click();
    await visible(page.locator('.map-crumbs a[href="#/graph/%40project/quality"]'));
    for(const route of ["notes","replay"]){
      await page.goto(field+route);
      await visible(page.locator(route==="notes"?".postit h3":".tl-list li").filter({hasText:publicTitle}).first());
      if(route==="notes")await visible(page.getByText(publicBody,{exact:true}));
      const markup=await page.locator("main").innerHTML();
      for(const ref of refs)assert.ok(!markup.includes(ref),"Viewer "+route+" exposed a source");
    }
    await page.goto(field+"notes");
    await visible(page.locator(".score-chart"));
    const slots=await page.locator(".score-chart").evaluate(svg=>({
      labels:[...svg.querySelectorAll("text[text-anchor=middle]")].map(e=>[e.textContent,e.getAttribute("x"),e.parentNode.querySelector("title").textContent]),
      inside:[...svg.querySelectorAll("text")].every(e=>{
        const b=e.getBBox(),v=svg.viewBox.baseVal;
        return b.x>=v.x&&b.y>=v.y&&b.x+b.width<=v.x+v.width&&b.y+b.height<=v.y+v.height;
      }),
      dots:[...svg.querySelectorAll("circle")].map(e=>e.getAttribute("cx"))
    }));
    assert.ok(slots.inside,"Score labels outside the viewBox");
    assert.deepEqual(slots.labels.map(l=>l[2]),versions.map(v=>v.version));
    versions.forEach(({label},i)=>assert.match(slots.labels[i][0],label));
    const centers=slots.labels.map(l=>l[1]);
    assert.equal(new Set(centers).size,versions.length);
    assert.deepEqual(slots.dots,[...centers,centers[0]]);
    for(const route of ["graph","notes","history"]){
      const response=await page.request.get(root+"/console/v1/p/field/"+route);
      assert.ok(response.ok());
      const data=await response.text();
      for(const ref of refs)assert.ok(!data.includes(ref),"Viewer "+route+" response exposed a source");
      assert.ok(data.includes(publicTitle)&&data.includes(publicBody),"Viewer "+route+" lost note text");
    }
    await page.setExtraHTTPHeaders({"X-Console-Identity":"ops"});
    await page.reload();
    await visible(page.getByRole("link",{name:external,exact:true}));
    await visible(page.getByText(body,{exact:true}));
    for(const ref of refs)assert.ok((await page.locator(".postit").innerText()).includes(ref));
    await page.goto(field+"replay");
    await visible(page.getByText("added "+noteTitle,{exact:true}));
    await page.setExtraHTTPHeaders({});
    await page.reload();
    await visible(page.locator("#tl-journal").getByText("added "+publicTitle,{exact:true}));
    await page.setViewportSize({width:1060,height:480});
    await page.locator('[data-tl="next"]').evaluate(el=>window.scrollBy(0,el.getBoundingClientRect().top-50));
    const replayY=await page.evaluate(()=>window.scrollY);
    assert.ok(replayY>0);
    await page.getByRole("button",{name:"Previous step",exact:true}).click();
    assert.equal(await page.evaluate(()=>window.scrollY),replayY);
    const firstStep=await page.locator("#tl-scrub").inputValue();
    await page.keyboard.press("ArrowLeft");
    assert.equal(Number(await page.locator("#tl-scrub").inputValue()),Number(firstStep)-1);
    assert.equal(await page.evaluate(()=>window.scrollY),replayY);
    await page.locator("#tl-journal button").first().evaluate(el=>el.click());
    assert.equal(await page.evaluate(()=>window.scrollY),replayY);
    assert.ok(page.url().endsWith("/replay/1"));
    await page.keyboard.press("Home");
    const revisionZero=await page.locator("#tl-position").textContent();
    await page.keyboard.press("j");
    assert.notEqual((await page.locator("#tl-position").textContent()).split("Rev ").pop(),revisionZero.split("Rev ").pop());
    assert.ok(page.url().endsWith("/replay/1"));
    await page.keyboard.press("+");
    assert.equal(await page.locator('[data-tl="speed"]').textContent(),"2×");
    await page.keyboard.press("?");
    await visible(page.getByRole("dialog").getByText("Fit graph",{exact:true}));
    await page.keyboard.press("Escape");
    assert.equal(await page.evaluate(()=>window.scrollY),replayY);
    await page.keyboard.press("Space");
    await page.waitForFunction(()=>Number(document.getElementById("tl-scrub").value)>1);
    await page.keyboard.press("Space");
    assert.equal(await page.locator('[data-tl="play"]').textContent(),"Play");
    await page.keyboard.press("End");
    await page.locator(".replay-node.visible").first().evaluate(el=>el.dispatchEvent(new MouseEvent("click",{bubbles:true})));
    assert.equal(await page.evaluate(()=>window.scrollY),replayY);
    await page.keyboard.press("End");
    await page.setViewportSize({width:1360,height:900});
    await page.evaluate(()=>window.scrollTo(0,0));
    await page.screenshot({path:shot("desktop-replay"),animations:"disabled"});
    await page.setViewportSize({width:390,height:844});
    await page.setExtraHTTPHeaders({"X-Console-Identity":"ops"});
    await page.goto(root+"/p/demo/"+runHash);
    await visible(page.getByRole("button",{name:"Step project"}));
    page.once("dialog",dialog=>dialog.accept("Checked the run output"));
    await page.getByRole("button",{name:"Approve · check/report",exact:true}).click();
    await retry(async()=>(await current()).find(m=>m.id==="compatibility").actions[1].status==="succeeded");
    await page.getByRole("button",{name:"Resume project"}).click();
    await retry(async()=>(await pilot()).mode==="running");
    await page.goto(root+"/p/demo/#/overview");
    await retry(async()=>(await pilot()).mode==="running");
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
