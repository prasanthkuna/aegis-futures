/* All requests use a local synthetic API; no exchange credentials or orders. */
const assert=require("node:assert/strict");
const http=require("node:http");
const {spawn}=require("node:child_process");
const {mkdirSync}=require("node:fs");
const {join}=require("node:path");
const {chromium}=require("playwright");
const TOKEN="synthetic-dashboard-test-token";
const port=31234;
const now=()=>new Date().toISOString();
let state={mode:"paper",position:false,positionFail:false,summaryFail:false,unknown:false,stale:false,liquidation:false,eventsFail:false};
let requests=[], writes=[];
const response=(res,code,data)=>{res.writeHead(code,{"Content-Type":"application/json"});res.end(JSON.stringify(data));};
const mock=http.createServer((req,res)=>{
  const path=new URL(req.url,"http://localhost").pathname;
  requests.push({path,method:req.method});
  if(req.headers.authorization!==`Bearer ${TOKEN}`)return response(res,401,{message:"unauthorized"});
  if(req.method==="POST"){writes.push(path);return response(res,200,{ok:true,message:"paper fixture"});}
  const practice=state.mode==="paper";
  const signal={rank:1,symbol:"BTCUSDT",side:"LONG",strength:100,playbook:"S4_SQUEEZE_LIBERAL",isCore:true,playbookTriggered:true,canExecute:true,willFire:true};
  const status={state:state.unknown?"UNKNOWN":"SCANNING",tradingMode:"core_swing",tradingEnabled:true,paperMode:practice,paused:false,armed:true,liveExecutionWired:!practice,universeSize:3,testnet:false};
  const summary={mode:practice?"paper":"live",accountBalance:516.4,activeCapitalUsd:500,openPnl:state.position?-2:0,netPnlAfterFees:16.4,todayPnl:6.2,weeklyPnl:10.1,feesPaid:1.6,currentDrawdown:12,hasOpenPosition:state.position,testnet:false};
  const position={hasPosition:state.position,position:state.position?{symbol:"BTCUSDT",side:"LONG",entryPrice:100000,markPrice:99900,leverage:5,remainingQty:0.02,stopPrice:99000,takeProfitPrice:102000,unrealizedPnl:-2,paper:practice,guardianStatus:"paper",liquidationPrice:state.liquidation?80000:undefined}:null};
  const session={session:"CORE_1H",tradesToday:2,maxTradesPerDay:4};
  const data={
    "/status":status,"/dashboard/summary":summary,"/position/live":position,
    "/signals":{universe:[signal],signals:[signal],heartbeat:{lastScanAt:state.stale?new Date(Date.now()-300000).toISOString():now(),symbolsScanned:3,marketDataHealthy:true}},
    "/signals/session":session,"/risk-events":{events:state.unknown?[{id:1,type:"unknown_execution",message:"Original reference TEST-001",timestamp:now(),severity:"critical",resolved:false}]:[]},
    "/analytics/playbooks":{stats:[{playbook:"S4_SQUEEZE_LIBERAL",trades:4,winRate:.5,netPnl:16.4}]},
    "/dashboard/strategy-truth":{closedTradeCount:4,winRate:.5,expectancyAfterFees:4.1,profitFactor:2},
    "/trades/closed":{trades:[]},"/signals/feed":{events:[]},"/config/current":{activeCapitalUsd:500,riskPerTradeUsd:5,maxTradesPerDay:4,dailyHardStopUsd:15,weeklyHardStopUsd:40,maxLeverage:5}
  };
  if(path==="/position/live"&&state.positionFail || path==="/dashboard/summary"&&state.summaryFail || path==="/risk-events"&&state.eventsFail)return response(res,503,{message:"fixture unavailable"});
  return response(res,path in data?200:404,data[path]??{message:"not found"});
});
const wait=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
  await new Promise(r=>mock.listen(0,"127.0.0.1",r));
  const base=`http://127.0.0.1:${mock.address().port}`;
  const server=spawn(process.execPath,[require.resolve("next/dist/bin/next"),"dev","--hostname","127.0.0.1","--port",String(port)],{
    cwd:join(__dirname,".."),env:{...process.env,AEGIS_API_BASE_URL:base,AEGIS_ADMIN_TOKEN:TOKEN,NEXT_TELEMETRY_DISABLED:"1"},stdio:["ignore","pipe","pipe"]
  });
  let log="";server.stdout.on("data",d=>log+=d);server.stderr.on("data",d=>log+=d);
  let browser;
  const origin=`http://127.0.0.1:${port}`;
  try{
    for(let i=0;i<120;i++){try{const r=await fetch(origin);if(r.ok)break;}catch{}await wait(400);if(i===119)throw Error(log);}
    console.log("Fixture server ready; testing proxy.");
    let before=requests.length;
    const anonymous=await fetch(origin+"/api/aegis/bot/start",{method:"POST"});
    assert.equal(anonymous.status,401);assert.equal(requests.length,before,"anonymous request must not reach upstream");
    const unauthorized=await fetch(origin+"/api/aegis/dashboard/summary",{headers:{Authorization:"Bearer wrong"}});
    assert.equal(unauthorized.status,401);assert.equal(requests.length,before);
    const unsupported=await fetch(origin+"/api/aegis/unlisted",{headers:{Authorization:`Bearer ${TOKEN}`}});
    assert.equal(unsupported.status,404);
    console.log("Proxy authorization verified; opening browser.");
    browser=await chromium.launch({headless:true,executablePath:process.env.CHROMIUM_PATH||undefined,args:["--no-sandbox"]});
    const page=await browser.newPage({viewport:{width:1440,height:1050},deviceScaleFactor:1});
    const errors=[];page.on("pageerror",e=>errors.push(e.message));
    await page.goto(origin);
    await page.getByLabel("Dashboard access token").fill(TOKEN);
    await page.getByRole("button",{name:"Unlock",exact:true}).click();
    await page.getByRole("heading",{name:"Practice money",exact:true}).waitFor();
    await page.locator(".balance-value").filter({hasText:"$516.40"}).waitFor();
    assert.equal(await page.getByText("50.0%",{exact:true}).count(),1);
    assert.equal(await page.getByText("$10.10",{exact:true}).count(),1);
    assert.equal(await page.getByText("No open trade",{exact:true}).count(),1);
    assert.equal(await page.getByText("Strength 100",{exact:true}).count(),0);
    await page.getByRole("button",{name:"Start practice",exact:true}).waitFor();
    if(process.env.AEGIS_SCREENSHOT_DIR){mkdirSync(process.env.AEGIS_SCREENSHOT_DIR,{recursive:true});await page.screenshot({path:join(process.env.AEGIS_SCREENSHOT_DIR,"desktop-practice.png"),fullPage:true});}
    async function refresh(){const seen=page.waitForResponse(r=>r.url().endsWith("/api/aegis/position/live"));await page.getByRole("button",{name:"Refresh",exact:true}).click();await seen;}
    state.positionFail=true;await refresh();await page.getByRole("heading",{name:"Unable to confirm open trades",exact:true}).waitFor();
    assert.equal(await page.getByText("No open trade",{exact:true}).count(),0);
    assert.equal(await page.getByRole("button",{name:"Start practice",exact:true}).isDisabled(),true);
    state.positionFail=false;state.position=true;await refresh();await page.getByRole("heading",{name:"BTC trade open",exact:true}).waitFor();
    await page.getByText("Not supplied by the engine").waitFor();
    state.liquidation=true;await refresh();await page.getByText("19.9% from reference price").waitFor();
    state.unknown=true;await refresh();await page.getByText("Order or reconciliation status unknown",{exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Start practice",exact:true}).isDisabled(),true);
    state.unknown=false;state.position=false;state.stale=true;await refresh();await page.getByText("Market status is stale",{exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Start practice",exact:true}).isDisabled(),true);
    state.stale=false;state.summaryFail=true;await refresh();await page.getByRole("heading",{name:"Trading mode unconfirmed",exact:true}).waitFor();
    assert.equal(await page.locator(".balance-value").filter({hasText:"$516.40"}).count(),0);
    state.summaryFail=false;state.mode="live";await refresh();await page.getByRole("heading",{name:"Real money connected",exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Start practice",exact:true}).count(),0);
    const livePost=await fetch(origin+"/api/aegis/execute",{method:"POST",headers:{Authorization:`Bearer ${TOKEN}`,"Content-Type":"application/json"},body:JSON.stringify({symbol:"BTCUSDT"})});
    assert.equal(livePost.status,409);assert.equal(writes.length,0);
    state.mode="paper";state.position=true;state.liquidation=false;
    await page.setViewportSize({width:390,height:844});await refresh();await page.getByRole("heading",{name:"Practice money",exact:true}).waitFor();
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,"no horizontal scroll on mobile");
    // Validate every navigation view at representative narrow phones, tablets and desktop.
    for(const width of [320,360,390,414,768,1024,1440]){
      await page.setViewportSize({width,height:844});
      for(const view of ["Overview","Trade history","Safety alerts","Settings"]){
        await page.getByRole("button",{name:view,exact:true}).click();
        assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,`${view} at ${width}px must not overflow horizontally`);
      }
    }
    await page.getByRole("button",{name:"Overview",exact:true}).click();
    await page.setViewportSize({width:390,height:844});
    console.log("PASS: all four dashboard sections fit 320, 360, 390, 414, 768, 1024 and 1440px.");
    if(process.env.AEGIS_SCREENSHOT_DIR)await page.screenshot({path:join(process.env.AEGIS_SCREENSHOT_DIR,"mobile-practice.png"),fullPage:true});
    assert.deepEqual(errors,[]);
    console.log("PASS: anonymous and bad-token requests rejected; cumulative/week profit, 50% win rate, missing position, liquidation unavailable/available, unknown order, stale data, missing balance, real-mode controls, mobile layout.");
    console.log("PASS: zero mock trade writes and no live network requests.");
  } catch(e) { console.error("Next server log:",log); throw e; } finally {if(browser)await browser.close();server.kill("SIGTERM");mock.close();}
}
main().catch(e=>{console.error(e);process.exitCode=1});
