import test from "node:test";
import assert from "node:assert/strict";
import { tradingMode, positionState, feedState } from "../lib/dashboard-state.ts";
import { money } from "../lib/wording.ts";

test("mode requires agreement of both verified endpoints", () => {
  assert.equal(tradingMode({paperMode:false,testnet:true},{mode:"demo",testnet:true}),"demo");
  assert.equal(tradingMode({paperMode:false,testnet:false},{mode:"demo",testnet:true}),"unknown");
  assert.equal(tradingMode({paperMode:false,testnet:true},{mode:"live",testnet:false}),"unknown");
  assert.equal(tradingMode({paperMode:false,testnet:false},{mode:"live",testnet:false}),"real");
  assert.equal(tradingMode({paperMode:true,testnet:true},{mode:"paper",testnet:true}),"practice");
});
test("flat requires explicit verified result, never loading or errors", () => {
  const now=100000;
  assert.equal(positionState(undefined,now),"unknown");
  assert.equal(positionState({ok:false,error:"timeout"},now),"unknown");
  assert.equal(positionState({ok:true,receivedAt:now,value:{hasPosition:false}},now),"unknown");
  assert.equal(positionState({ok:true,receivedAt:now,value:{verified:true,hasPosition:false}},now),"none");
  assert.equal(positionState({ok:true,receivedAt:0,value:{verified:true,hasPosition:false}},now),"unknown");
});
test("missing is not zero and stale or future scans cannot be healthy", () => {
  assert.equal(money(undefined),"Not available");
  assert.equal(money(0),"$0.00");
  assert.equal(feedState({marketDataHealthy:true,lastScanAt:new Date(100000).toISOString()},0),"stale");
  assert.equal(feedState({marketDataHealthy:true,lastScanAt:new Date(0).toISOString()},100000),"stale");
});
