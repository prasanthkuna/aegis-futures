const { chromium } = require(process.cwd() + '/node_modules/playwright');
const assert = require('node:assert/strict');
const routes = ['/', '/strategy', '/scorecard','/position','/history','/safety','/settings'];
const widths = [320,390,768,1440];
const iso = new Date().toISOString();
const summary = {mode:'demo',testnet:true,accountVerified:true,ledgerVerified:false,reconciliationVerified:false,equity:512.28,exchangeWalletBalance:500,availableMargin:450,openPnl:12.28,hasOpenPosition:true,killSwitchActive:false};
const status = {state:'IN_POSITION',paperMode:false,testnet:true,armed:true,tradingEnabled:true,tradingMode:'polar_short',universeSize:20};
const pos = {symbol:'BTCUSDT',side:'LONG',entryPrice:90000,markPrice:91000,stopPrice:89000,takeProfitPrice:94000,liquidationPrice:72000,unrealizedPnl:12.28,leverage:5,marginType:'ISOLATED',remainingQty:.01228,riskUsd:5,guardianStatus:'active',exchangeVerified:true,protectionVerified:true,maxHoldSeconds:129600,heldSeconds:1400,adlVerified:true,adlQuantile:0,playbook:'S4_SQUEEZE_LIBERAL'};
const data = {
 '/dashboard/summary':summary, '/status':status,'/position/live':{hasPosition:true,verified:true,position:pos},'/signals':{heartbeat:{lastScanAt:iso,marketDataHealthy:true,symbolsScanned:20},signals:[]},'/risk-events':{events:[]},'/config/current':{activeCapitalUsd:500,riskPerTradeUsd:5,maxTradesPerDay:0,configuredMaxTradesPerDay:4,dailyHardStopUsd:15,weeklyHardStopUsd:40,maxLeverage:5,maxOpenPositions:1,testnet:true,dailyTradeCapActive:false},'/signals/session':{tradesToday:3,maxTradesPerDay:0,session:'CORE_1H'},'/strategy/radar':{items:[{symbol:'BTCUSDT',playbook:'S4_SQUEEZE_LIBERAL',readiness:75,ruleChecks:[],price:91000,side:'LONG',waitReason:'waiting_range_break',cohort:'core_validated',nextBarCheck:iso}],universeSize:20}, '/research/tournament':{available:false,reason:'No report generated',candidates:['S4','EMA']},'/trades/closed':{trades:[{id:1,symbol:'BTCUSDT',side:'LONG',exitTime:iso,netPnl:5.21,grossPnl:6,fees:.79,funding:0,quantity:.01,exitReason:'core_tp_rr',mode:'live'}]},'/signals/feed':{events:[]}, '/signals/polar/feed':{healthy:true,lastPostId:'1',lastReceivedAt:iso,posts:[{postId:'1',status:'accepted',symbol:'BTCUSDT',side:'SHORT'}],strategy:'Polar Short',backtestNote:'Backtest only'}
};
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']});
 let errors=[]; const page=await browser.newPage();
 page.on('pageerror',e=>errors.push(String(e)));
 let authorized=true, variant='normal';
 await page.route('**/api/**',async route=>{
  const u=new URL(route.request().url());
  if (u.pathname==='/api/auth/session') return route.fulfill({json:{authenticated:authorized}});
  if (route.request().method()!=='GET') throw Error('Unexpected mutation');
  const key=u.pathname.replace('/api/aegis','');
  if (variant==='failure' && key==='/position/live') return route.fulfill({status:503,json:{error:'down'}});
  return route.fulfill({json:data[key] || {}});
 });
 const failures=[];
 for(const route of routes){
   await page.setViewportSize({width:390,height:844});
   await page.goto((process.env.TEST_BASE_URL || 'http://127.0.0.1:3311')+route,{waitUntil:'domcontentloaded',timeout:90000});
   await page.getByRole('navigation').waitFor({timeout:15000});
   await page.waitForTimeout(700);
   for(const w of widths){
     await page.setViewportSize({width:w,height:844});
     const dims=await page.evaluate(()=>({w:innerWidth,scroll:document.documentElement.scrollWidth}));
     if(dims.scroll>dims.w+1)failures.push(route+' '+w+' overflow '+dims.scroll);
   }
   if(route==='/') await page.screenshot({path:(process.env.TEST_ARTIFACT_DIR || '/tmp')+'/aegis-overview-desktop.png',fullPage:true});
   if(route==='/position') {await page.setViewportSize({width:390,height:844}); await page.screenshot({path:(process.env.TEST_ARTIFACT_DIR || '/tmp')+'/aegis-position-mobile.png',fullPage:true});}
   if(route==='/settings') await page.getByText('Polar Short settings').waitFor();
   if(route==='/history'){await page.getByPlaceholder('BTC').fill('DOGE'); await page.getByText('No trades match your coin filter.').waitFor();}
   console.log('PASS',route, widths.join('/'));
 }
 variant='failure'; await page.goto((process.env.TEST_BASE_URL || 'http://127.0.0.1:3311')+'/position'); await page.getByRole('heading',{name:'Position not verified'}).waitFor(); assert.equal(await page.getByRole('heading',{name:'No open trade'}).count(),0);
 console.log('PASS unavailable position');
 authorized=false; await page.goto((process.env.TEST_BASE_URL || 'http://127.0.0.1:3311')+'/'); await page.getByRole('heading',{name:'Your private workstation'}).waitFor(); assert.equal(await page.getByText('$512.28').count(),0);
 console.log('PASS unauthenticated dashboard');
 assert.deepEqual(failures,[]); assert.deepEqual(errors,[]);
 await browser.close();
})().catch(e=>{console.error(e);process.exit(1)});
