import test from "node:test";
import assert from "node:assert/strict";
import { tradingMode, canPractice, positionState, feedState, unknownOrder } from "../lib/dashboard-state.ts";
import { money, positivePrice, percent, reason, strategy, MISSING } from "../lib/wording.ts";

const now = Date.now();
const ok = value => ({ok:true,value,receivedAt:now});
test("missing, errored and stale positions never appear as flat",()=>{
  assert.equal(positionState(undefined,now),"unknown");
  assert.equal(positionState({ok:false,error:"failed"},now),"unknown");
  assert.equal(positionState(ok(null),now),"unknown");
  assert.equal(positionState({...ok({hasPosition:false}),receivedAt:now-100000},now),"unknown");
  assert.equal(positionState(ok({hasPosition:false}),now),"none");
  assert.equal(positionState(ok({hasPosition:true,position:{}}),now),"unknown");
  assert.equal(positionState(ok({hasPosition:true,position:{symbol:"BTCUSDT"}}),now),"open");
});
test("only verified isolated practice mode is permitted",()=>{
  assert.equal(canPractice({paperMode:true,liveExecutionWired:false},{mode:"paper"}),true);
  assert.equal(canPractice({paperMode:true},{mode:"paper"}),false);
  assert.equal(canPractice({paperMode:true,liveExecutionWired:true},{mode:"paper"}),false);
  assert.equal(canPractice({paperMode:false,liveExecutionWired:true},{mode:"live",testnet:false}),false);
  assert.equal(tradingMode({paperMode:false},{mode:"live",testnet:true}),"demo");
  assert.equal(tradingMode({paperMode:true},{mode:"live"}),"unknown");
});
test("market status requires timestamp and rejects stale scan",()=>{
  assert.equal(feedState(undefined,now),"unknown");
  assert.equal(feedState({marketDataHealthy:true,lastScanAt:new Date(now-120000).toISOString()},now),"stale");
  assert.equal(feedState({marketDataHealthy:false,lastScanAt:new Date(now).toISOString()},now),"unhealthy");
  assert.equal(feedState({marketDataHealthy:true,lastScanAt:new Date(now).toISOString()},now),"reported-healthy");
});
test("unknown orders and missing values are explicit",()=>{
  assert.equal(unknownOrder([{type:"unknown_execution",resolved:false,message:"reference TEST"}]).active,true);
  assert.equal(unknownOrder([{type:"unknown_execution",resolved:true,message:"reference TEST"}]).active,false);
  assert.equal(unknownOrder([],"UNKNOWN").active,true);
  assert.equal(money(undefined),MISSING);
  assert.equal(money(0),"$0.00");
  assert.equal(positivePrice(0),MISSING);
  assert.equal(percent(undefined),MISSING);
  assert.match(reason("unknown_execution"),/Do not place another/);
  assert.equal(strategy("S4_SQUEEZE_LIBERAL")[0],"Breakout after a quiet period");
});
