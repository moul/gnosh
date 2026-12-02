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
const bin = name => path.resolve(".work", name);
const shot = name => path.resolve(".work", name+".png");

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
    const capture = async name=>{await page.evaluate(()=>document.fonts.ready);await page.screenshot({path:shot(name),fullPage:true,animations:"disabled"})};
    await page.goto(pathToFileURL(bin("demo.html")).href);
    await visible(page.getByRole("heading",{name:"Objective graph"}));
    assert.equal(await page.locator(".edges>path").count(),4);
    await page.locator('[data-objective="OBJ-04"]').click();
    await visible(page.locator(".inspector").getByText("Blocked"));
    await page.locator('[data-objective="OBJ-02"]').click();
    await capture("roadmap");
    await page.getByRole("link",{name:"Open the mission"}).click();
    await visible(page.getByRole("heading",{name:"Mem tree"}));
    await capture("mission");
    await page.locator('[data-frame="rebuild"]').click();
    await visible(page.getByText("Why this action was dropped"));
    await page.locator('.trace-note a').click();
    await visible(page.locator('[data-evidence="OBS-07"]'));
    await page.getByRole("link",{name:"Prompt and run"}).click();
    await visible(page.getByText("In engineering/nested/verify",{exact:false}));
    await page.getByRole("link",{name:"Fleet",exact:false}).first().click();
    await visible(page.getByText("Accept the manifest validator?"));
    assert.equal(await page.locator(".session-table tbody tr").count(),2);
    await capture("fleet");
    await page.getByRole("button",{name:"Next event"}).click();
    await page.setViewportSize({width:390,height:844});
    await page.goto(pathToFileURL(bin("demo.html")).href+"#/roadmap");
    await visible(page.getByRole("heading",{name:"Objective graph"}));
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await page.getByRole("button",{name:"List"}).click();
    assert.equal(await page.locator(".goal-list-row").count(),4);
    await page.setViewportSize({width:1440,height:960});
    console.log("Offline: graph, mem, reasons, observation, prompt, fleet, two sessions and mobile layout");

    let daemon=startDaemon();
    await retry(()=>socketRequest(socket,"GET","/v1/health"));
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
    const readPid=async m=>fs.readFile(path.join(state,"control",m.id,m.actions[0].run_key,"pid"),"utf8");
    const pids=await Promise.all(running.map(readPid));
    const consoleProcess=start("swarm-console",["-listen","127.0.0.1:0","-daemon-socket",socket]);
    const [address]=await once(consoleProcess.stdout,"data");
    const url=String(address).trim();
    await page.goto(url+"/#/fleet");
    await visible(page.getByText("Live feed"));
    await visible(page.getByRole("heading",{name:"validation",exact:true}));
    const ids=await page.locator(".session-table .session-link").allTextContents();
    assert.equal(ids.length,2);
    await page.locator(".session-table .session-link").first().click();
    await visible(page.getByText("Check compatibility"));
    const runURL=page.url();
    await stop(daemon);
    await visible(page.getByText("Reconnecting…"));
    await visible(page.getByText("Check compatibility"));
    daemon=startDaemon();
    await retry(()=>socketRequest(socket,"GET","/v1/health"));
    await visible(page.getByText("Live feed"));
    assert.equal(page.url(),runURL);
    await page.getByRole("link",{name:"Fleet",exact:false}).first().click();
    assert.deepEqual(await page.locator(".session-table .session-link").allTextContents(),ids);
    assert.deepEqual(await Promise.all(running.map(readPid)),pids);
    for(const m of running){
      await fs.writeFile(path.join(state,"control",m.id,m.actions[0].run_key,"release"),"");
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
    assert.deepEqual(errors,[]);
    console.log("Daemon: two simultaneous missions, unavailable then reconnected, same session IDs and PIDs, each proof attached correctly");
  } finally {
    await browser?.close();
    await Promise.all(children.map(stop));
    await fs.rm(state,{recursive:true,force:true});
  }
})().catch(error=>{console.error(error);process.exitCode=1});
