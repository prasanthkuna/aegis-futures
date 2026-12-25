"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError, loginOperator, logoutOperator, operatorSession } from "@/lib/api";
import { feedState, fresh, positionState, tradingMode, unknownOrder, value } from "@/lib/dashboard-state";
import type { Result, TradingMode } from "@/lib/dashboard-state";
import { coin, direction, engineState, MISSING, money, number, percent, positivePrice, reason, sessionName, strategy, timeLabel } from "@/lib/wording";
import type { BotConfig, BotStatus, ClosedTrade, PlaybookStat, PositionLiveData, ProSignal, RiskEvent, SessionCockpit, SignalFeedEvent, SignalsData, StrategyTruth, Summary } from "@/lib/types";

type Data = {
  summary: Result<Summary>; status: Result<BotStatus>; position: Result<PositionLiveData>;
  signals: Result<SignalsData>; session: Result<SessionCockpit>; events: Result<RiskEvent[]>;
  stats: Result<PlaybookStat[]>; truth: Result<StrategyTruth>; trades: Result<ClosedTrade[]>;
  feed: Result<SignalFeedEvent[]>; config: Result<BotConfig>;
};
const POLL_MS_ALT = 5000;
const POLL_MS_CORE = 30000;
async function read<T>(path: string, signal?: AbortSignal): Promise<Result<T>> {
  try { return {ok:true, value:await api<T>(path,{signal}), receivedAt:Date.now()}; }
  catch(e) { return {ok:false,error:e instanceof Error ? e.message : "Unable to load."}; }
}
async function load(signal: AbortSignal): Promise<Data> {
  const [summary,status,position,signals,session,events,stats,truth,trades,feed,config] = await Promise.all([
    read<Summary>("/dashboard/summary",signal),read<BotStatus>("/status",signal),read<PositionLiveData>("/position/live",signal),
    read<SignalsData>("/signals",signal),read<SessionCockpit>("/signals/session",signal),read<{events:RiskEvent[]}>("/risk-events",signal),
    read<{stats:PlaybookStat[]}>("/analytics/playbooks",signal),read<StrategyTruth>("/dashboard/strategy-truth",signal),read<{trades:ClosedTrade[]}>("/trades/closed",signal),
    read<{events:SignalFeedEvent[]}>("/signals/feed",signal),read<BotConfig>("/config/current",signal),
  ]);
  function unwrap<T,K extends string>(r:Result<Record<K,T[]>>,key:K):Result<T[]> {
    if (!r.ok) return r;
    if (!Array.isArray(r.value?.[key])) return {ok:false,error:"Response is incomplete."};
    return {...r,value:r.value[key]};
  }
  return {summary,status,position,signals,session,events:unwrap(events,"events"),stats:unwrap(stats,"stats"),truth,trades:unwrap(trades,"trades"),feed:unwrap(feed,"events"),config};
}
function tone(n?: number) {return typeof n==="number" ? n>0 ? "positive" : n<0 ? "negative" : "" : ""}
function Metric({label, v, hint, sign}:{label:string;v:string;hint?:string;sign?:number}) {
  return <div className="metric"><span>{label}</span><strong className={tone(sign)}>{v}</strong>{hint&&<small>{hint}</small>}</div>;
}
function Card({title, eyebrow, children, className=""}:{title:string;eyebrow?:string;children:React.ReactNode;className?:string}) {
  return <section className={`card ${className}`}>{eyebrow&&<div className="eyebrow">{eyebrow}</div>}<h2>{title}</h2>{children}</section>;
}
function Detail({children,label="Technical details"}:{children:React.ReactNode;label?:string}) {
  return <details className="detail"><summary>{label}</summary>{children}</details>;
}
function orderWarning(mode: TradingMode) {
  return mode==="practice" ? "Simulated orders only." : mode==="demo" ? "Orders will be sent to the Binance Demo exchange." : mode==="real" ? "REAL-MONEY orders will be sent to Binance." : "The trading mode could not be confirmed.";
}
function SignalRow({s,showExecute,canEnter,busy,onExecute}:{s:ProSignal;showExecute:boolean;canEnter:boolean;busy:boolean;onExecute:(symbol:string)=>void}) {
  const [name,desc]=strategy(s.playbook);
  const eligible=s.playbookTriggered===true && s.canExecute===true;
  return <article className="watch-row">
    <div className="watch-top"><strong>{coin(s.symbol)}</strong><span className={eligible?"badge good":"badge neutral"}>{eligible?"Rules met":s.playbookTriggered?"Waiting for safety checks":"Watching"}</span></div>
    <h3>{name}</h3><p>{desc}</p>
    <p className="small">{s.side?direction(s.side):"No direction confirmed."} {eligible ? "Strategy conditions and entry checks are reported as met." : reason(s.blockReason)}</p>
    <Detail><dl><dt>Strategy ID</dt><dd>{s.playbook||MISSING}</dd><dt>Side</dt><dd>{s.side||MISSING}</dd><dt>Price</dt><dd>{positivePrice(s.price)}</dd><dt>Rule score (not a chance of winning)</dt><dd>{s.isCore?"Not applicable to fixed rules":number(s.strength)}</dd><dt>Block reason</dt><dd>{s.blockReason||"None reported"}</dd></dl><p>Order-flow and positioning inputs may be unavailable; no interpretation is inferred from zero.</p></Detail>
    {showExecute&&eligible&&<button className="button secondary" disabled={!canEnter||busy} onClick={()=>onExecute(s.symbol)}>Enter via signal engine</button>}
  </article>
}
export default function Home() {
  const [data,setData]=useState<Data|null>(null);
  const [operator,setOperator]=useState(false);
  const [signInOpen,setSignInOpen]=useState(false);
  const [passwordDraft,setPasswordDraft]=useState("");
  const [busy,setBusy]=useState(false);
  const [notice,setNotice]=useState("");
  const [now,setNow]=useState(Date.now());
  const [tab,setTab]=useState<"overview"|"history"|"safety"|"settings">("overview");
  const [settings,setSettings]=useState<{active:string;risk:string;trades:string;day:string;week:string;lev:string}|null>(null);
  const request=useRef<AbortController|null>(null);
  const refresh=useCallback(async()=>{
    request.current?.abort();
    const c=new AbortController();request.current=c;
    const result=await load(c.signal);
    if(c.signal.aborted)return;
    setData(result);setNow(Date.now());
  },[]);
  useEffect(()=>{
    operatorSession().then(setOperator).catch(()=>setOperator(false));
    return ()=>request.current?.abort();
  },[]);
  const isCore=data?.status.ok===true && data.status.value.tradingMode==="core_swing";
  useEffect(()=>{
    void refresh();
    const id=setInterval(()=>void refresh(),isCore?POLL_MS_CORE:POLL_MS_ALT);
    const timer=setInterval(()=>setNow(Date.now()),5000);
    return ()=>{clearInterval(id);clearInterval(timer);request.current?.abort();};
  },[refresh,isCore]);

  const status=fresh(data?.status,now)?data!.status.value:undefined;
  const summary=fresh(data?.summary,now)?data!.summary.value:undefined;
  const signalData=fresh(data?.signals,now)?data!.signals.value:undefined;
  const session=fresh(data?.session,now)?data!.session.value:undefined;
  const events=fresh(data?.events,now)?data!.events.value:undefined;
  const config=fresh(data?.config,now)?data!.config.value:undefined;
  const truth=fresh(data?.truth,now)?data!.truth.value:undefined;
  const stats=fresh(data?.stats,now)?data!.stats.value:undefined;
  const trades=fresh(data?.trades,now)?data!.trades.value:undefined;
  const feed=fresh(data?.feed,now)?data!.feed.value:undefined;
  const mode=tradingMode(status,summary);
  const positionFlag=positionState(data?.position,now);
  const ps=(summary && typeof summary.hasOpenPosition==="boolean" && positionFlag!=="unknown" && summary.hasOpenPosition!==(positionFlag==="open"))?"unknown":positionFlag;
  const pos=ps==="open"?value(data?.position)?.position:undefined;
  const health=feedState(signalData?.heartbeat,now);
  const unknown=unknownOrder(events,status?.state);
  const rows=Array.isArray(signalData?.universe)?signalData.universe:[];
  const watch=rows.length?rows:Array.isArray(signalData?.signals)?signalData.signals:[];
  const showExecute=operator && !isCore;
  const canEnter=operator && ps==="none" && events!==undefined && !unknown.active && health==="reported-healthy" && status?.armed===true && status.tradingEnabled===true;
  const equity=typeof summary?.accountBalance==="number" && typeof summary.openPnl==="number" ? summary.accountBalance+summary.openPnl : undefined;
  const distance=pos&&typeof pos.liquidationPrice==="number"&&pos.liquidationPrice>0&&pos.markPrice>0?Math.abs(pos.markPrice-pos.liquidationPrice)/pos.markPrice*100:undefined;
  const failed=data?Object.entries(data).filter(([,r])=>!r.ok).map(([key])=>key):[];

  async function signIn(e:React.FormEvent) {
    e.preventDefault();setBusy(true);setNotice("");
    try {await loginOperator(passwordDraft);setOperator(true);setSignInOpen(false);setNotice("Operator session active.");}
    catch(err) {setOperator(false);setNotice(err instanceof Error?err.message:"Sign-in failed.");}
    finally {setPasswordDraft("");setBusy(false);}
  }
  async function signOut() {
    setBusy(true);
    try {await logoutOperator();} finally {setOperator(false);setSettings(null);setBusy(false);setNotice("Signed out.");}
  }
  async function action(path:string,body?:object,confirmation?:string) {
    if(!operator){setSignInOpen(true);setNotice("Sign in as the operator to use controls. No action was sent.");return;}
    if(path==="/execute"&&!canEnter){setNotice("Unable to confirm a safe entry. No action was sent.");return;}
    if(confirmation&&!window.confirm(confirmation))return;
    setBusy(true);setNotice("");
    try {
      const res=await api<{ok?:boolean;message?:string}>(path,{method:"POST",body:body?JSON.stringify(body):undefined});
      setNotice(res?.message?`${res.ok===false?"Not done":"Done"}: ${res.message}`:"Action acknowledged. Checking the latest status.");
    }
    catch(err) {
      if(err instanceof ApiError&&err.status===401){setOperator(false);setSignInOpen(true);setNotice("Operator session expired or missing. Sign in again; no action was confirmed.");}
      else setNotice(`Cannot confirm the result${err instanceof Error&&err.message?` (${err.message})`:""}. Check status before trying again.`);
    }
    finally{setBusy(false);await refresh();}
  }
  function openSettings() {
    if(config)setSettings({active:String(config.activeCapitalUsd),risk:String(config.riskPerTradeUsd),trades:String(config.maxTradesPerDay),day:String(config.dailyHardStopUsd),week:String(config.weeklyHardStopUsd),lev:String(config.maxLeverage)});
    setTab("settings");
  }
  const modeTitle=mode==="practice"?"Practice money":mode==="demo"?"Demo exchange":mode==="real"?"Real money connected":"Trading mode unconfirmed";
  const modeText=mode==="practice"?"Simulated trades only. No exchange orders.":mode==="demo"?"Orders go to the Binance Demo exchange. No real money is at risk.":mode==="real"?"Real money may be at risk. Every control below acts on your Binance account.":"Waiting for verified account status. Treat missing information as unknown, not zero.";

  return <main className="shell">
    <header className="header">
      <div className="brand"><span className="brand-icon">A</span><div><strong>AEGIS</strong><small>Trading research dashboard</small></div></div>
      <div className="header-right">
        <button className="button quiet" onClick={()=>void refresh()} disabled={busy}>Refresh</button>
        {operator?<button className="button quiet" onClick={()=>void signOut()} disabled={busy}>Sign out</button>:<button className="button quiet" onClick={()=>setSignInOpen(v=>!v)}>Operator sign in</button>}
      </div>
    </header>
    {signInOpen&&!operator&&<section className="login card"><div className="eyebrow">OPERATOR ACCESS</div><h2>Sign in to use controls</h2><p>Viewing is open. Start, pause, kill, entries and settings need an operator session, kept in a secure server cookie. Never enter a Binance API key here.</p><form onSubmit={signIn}><label htmlFor="operator-password">Operator password</label><input id="operator-password" type="password" autoComplete="current-password" value={passwordDraft} onChange={e=>setPasswordDraft(e.target.value)} required/><button className="button primary" type="submit" disabled={busy||!passwordDraft.trim()}>Sign in</button></form></section>}
    <section className={`mode-banner mode-${mode}`} aria-live="polite"><div><div className="eyebrow">ACCOUNT MODE</div><h1>{modeTitle}</h1><p>{modeText}</p></div><span className="badge">{health==="reported-healthy"?"Engine reports data healthy":health==="stale"?"Market status is stale":health==="unhealthy"?"Data problem reported":"Market status unavailable"}</span></section>
    <nav className="nav" aria-label="Dashboard sections">
      {(["overview","history","safety","settings"] as const).map(n=><button key={n} className={tab===n?"nav-active":""} onClick={()=>n==="settings"?openSettings():setTab(n)}>{({overview:"Overview",history:"Trade history",safety:"Safety alerts",settings:"Settings"})[n]}</button>)}
    </nav>
    {notice&&<div role="status" className="notice">{notice}</div>}
    {(data===null||failed.length>0||!status||!summary)&&<div role="alert" className="warning">{data===null?"Loading account and market data…":`Some information is unavailable or stale. Do not rely on missing values. ${failed.length?failed.length+" data sections could not be loaded.":""}`}</div>}
    {status&&status.tradingEnabled===false&&mode!=="practice"&&<div role="status" className="warning">Trading switch is off. The engine scans but will not place exchange orders until <code>AegisTradingEnabled=1</code>.</div>}
    {unknown.active&&<section role="alert" className="warning strong-warning"><strong>Order or reconciliation status unknown</strong><p>The engine reported an unresolved order, a close still being reconciled, or a mismatch. Do not place another order until the original status is confirmed.</p>{unknown.event&&<Detail><p>{unknown.event.message}</p><p>Reported at {timeLabel(unknown.event.timestamp)}</p></Detail>}</section>}
    {tab==="overview"&&<>
      <section className="grid top-grid">
        <Card eyebrow="YOUR MONEY" title={mode==="practice"?"Practice account":"Account overview"} className="balance-card">
          <p className="balance-label">Account balance (closed results)</p><div className="balance-value">{money(summary?.accountBalance)}</div>
          <div className="small">Starting / allocated capital: {money(summary?.activeCapitalUsd)} · target $1,000 (not a forecast)</div>
          <div className="metrics-grid"><Metric label="Total closed profit / loss" v={money(summary?.netPnlAfterFees)} sign={summary?.netPnlAfterFees}/><Metric label="This week" v={money(summary?.weeklyPnl)} sign={summary?.weeklyPnl}/><Metric label="Today" v={money(summary?.todayPnl)} sign={summary?.todayPnl}/><Metric label="Open trade profit / loss" v={ps==="unknown"?MISSING:money(summary?.openPnl)} sign={ps==="unknown"?undefined:summary?.openPnl}/></div>
          <Detail label="More account figures"><div className="metrics-grid"><Metric label="Estimated value including open trade" v={ps==="unknown"?MISSING:money(equity)}/><Metric label="Trading fees so far" v={money(summary?.feesPaid)}/><Metric label="Funding recorded" v={mode==="practice"?"Not modeled in practice":money(summary?.fundingPaid)}/><Metric label="Deposits and transfers" v={mode==="practice"?"Not applicable":money(summary?.depositsTransfers)}/><Metric label="Biggest recorded drop from peak" v={money(summary?.currentDrawdown)}/><Metric label="Kill switch" v={summary?typeof summary.killSwitchActive==="boolean"?summary.killSwitchActive?"Active":"Off":MISSING:MISSING}/></div><p>Practice fills and funding are not equivalent to exchange execution.</p></Detail>
        </Card>
        <Card eyebrow="RIGHT NOW" title={ps==="unknown"?"Unable to confirm open trades":ps==="none"?"No open trade":`${coin(pos?.symbol)} trade open`} className={ps==="unknown"?"position-card caution":"position-card"}>
          {ps==="unknown"?<p>Position information is unavailable or stale. Check the exchange before making a decision.</p>:ps==="none"?<p>No position is reported by the latest successful position check.</p>:pos&&<>
            <div className="position-direction">{direction(pos.side)} · {number(pos.leverage)}× leverage</div>
            <div className={`trade-pnl ${tone(pos.unrealizedPnl)}`}>{money(pos.unrealizedPnl)}</div><p className="small">Open profit or loss, before remaining costs.</p>
            <div className="metrics-grid"><Metric label="Entry price" v={positivePrice(pos.entryPrice)}/><Metric label="Reference price" v={positivePrice(pos.markPrice)}/><Metric label="Stop-loss price" v={positivePrice(pos.stopPrice)}/><Metric label="Profit target price" v={positivePrice(pos.takeProfitPrice)}/><Metric label="Liquidation price" v={positivePrice(pos.liquidationPrice)} hint={distance===undefined?"Not supplied by the engine":`${percent(distance)} from reference price`}/><Metric label="Trade protection" v={pos.guardianStatus==="active"?"Engine reports active":pos.guardianStatus==="paper"||pos.paper===true?"Simulated protection":pos.guardianStatus==="stop_missing"?"Stop missing":MISSING}/></div>
            <p className="small">Stops may fill at worse prices during fast moves. Planned risk is not a guaranteed maximum loss.</p>
            <Detail><dl><dt>Exact side</dt><dd>{pos.side||MISSING}</dd><dt>SL / TP</dt><dd>{positivePrice(pos.stopPrice)} / {positivePrice(pos.takeProfitPrice)}</dd><dt>Quantity remaining</dt><dd>{number(pos.remainingQty,6)}</dd><dt>R multiple</dt><dd>{number(pos.rMultiple,2)}</dd><dt>Engine phase</dt><dd>{pos.exitPhase||MISSING}</dd><dt>Guardian state</dt><dd>{pos.guardianStatus||MISSING}</dd><dt>Client order ID</dt><dd>{pos.clientOrderId||MISSING}</dd><dt>Stop / target order IDs</dt><dd>{pos.stopOrderId??MISSING} / {pos.tpOrderId??MISSING}</dd></dl></Detail>
          </>}
          <div className="status-sub">Last position check: {data?.position.ok?timeLabel(new Date(data.position.receivedAt).toISOString()):MISSING}</div>
        </Card>
      </section>
      <Card eyebrow="STATUS & CONTROLS" title={engineState(status?.state)}>
        <p>{signalData&&health==="reported-healthy"?`${number(signalData.heartbeat?.symbolsScanned)} coins checked. ${number(signalData.signals?.length)} reported eligible setups.`:"Waiting for reliable strategy information."}</p>
        <div className="metrics-grid compact"><Metric label="Market period" v={sessionName(session?.session)} hint="Engine time band, not verified exchange hours"/><Metric label="Planned risk per trade" v={money(config?.riskPerTradeUsd)}/><Metric label="Trades today" v={session? `${number(session.tradesToday)} of ${number(session.maxTradesPerDay)}`:MISSING}/><Metric label="Daily loss limit" v={money(config?.dailyHardStopUsd)}/></div>
        {operator?<div className="actions">
          <button className="button primary" disabled={busy||unknown.active||ps==="unknown"} onClick={()=>void action("/bot/start",undefined,`Start the engine? ${orderWarning(mode)}`)}>Start</button>
          <button className="button secondary" disabled={busy} onClick={()=>void action("/bot/pause",undefined,"Pause new trades? Existing positions and their stops stay open.")}>Pause new trades</button>
          <button className="button danger" disabled={busy} onClick={()=>void action("/bot/kill",undefined,`Activate the kill switch and close Aegis-owned positions? ${orderWarning(mode)}`)}>Kill switch: stop & close</button>
        </div>:<div className="actions"><button className="button secondary" onClick={()=>setSignInOpen(true)}>Sign in to use controls</button><span className="small">Start, pause and kill require an operator session.</span></div>}
        <Detail><p>Raw engine state: {status?.state||MISSING}</p><p>Paused: {status?String(status.paused):MISSING} · Armed: {status?String(status.armed):MISSING} · Trading switch: {status?String(status.tradingEnabled):MISSING}</p><p>Last reported scan: {timeLabel(signalData?.heartbeat?.lastScanAt)}</p><p>Market data health is reported by the engine, not independent proof of freshness.</p></Detail>
      </Card>
      <Card eyebrow="WATCHLIST" title="What Aegis is watching">
        {!signalData||health==="stale"||health==="unhealthy"||health==="unknown"?<p>Signals are unavailable or cannot be confirmed fresh. No new entry is suggested.</p>:!watch.length?<p>No strategy setup was reported in the latest scan. Waiting can be the right decision.</p>:<div className="watch-grid">{watch.slice(0,12).map(s=><SignalRow key={s.symbol} s={s} showExecute={showExecute} busy={busy} canEnter={canEnter} onExecute={symbol=>void action("/execute",{symbol},`Enter ${coin(symbol)} through the signal engine's risk pipeline? ${orderWarning(mode)}`)}/>)}</div>}
        {watch.length>12&&<Detail label={`All ${watch.length} coins`}><div className="watch-grid">{watch.slice(12).map(s=><SignalRow key={s.symbol} s={s} showExecute={showExecute} busy={busy} canEnter={canEnter} onExecute={symbol=>void action("/execute",{symbol},`Enter ${coin(symbol)} through the signal engine's risk pipeline? ${orderWarning(mode)}`)}/>)}</div></Detail>}
      </Card>
      <Card eyebrow="RESULTS" title="Which strategies are working?">
        <div className="metrics-grid compact"><Metric label="Closed trades" v={number(truth?.closedTradeCount)}/><Metric label="Winning trades" v={truth&&truth.closedTradeCount>0?percent(typeof truth.winRate==="number"?truth.winRate*100:undefined):MISSING}/><Metric label="Average result after fees" v={truth&&truth.closedTradeCount>0?money(truth.expectancyAfterFees):MISSING}/><Metric label="Profit earned per $1 lost" v={truth&&truth.closedTradeCount>0?number(truth.profitFactor,2):MISSING}/></div>
        {!stats?<p>Strategy results unavailable.</p>:!stats.length?<p>No completed strategy results have been recorded yet.</p>:<div className="watch-grid">{stats.map(s=><article key={s.playbook} className="watch-row"><h3>{strategy(s.playbook)[0]}</h3><p>{number(s.trades)} trades · {s.trades>0?percent(typeof s.winRate==="number"?s.winRate*100:undefined):MISSING} winners</p><strong className={tone(s.netPnl)}>{money(s.netPnl)}</strong></article>)}</div>}
      </Card>
    </>}
    {tab==="history"&&<Card title="Trade history" eyebrow="CLOSED TRADES">
      {!trades?<p>Trade history unavailable.</p>:!trades.length?<p>No closed trades were reported.</p>:<div className="table-scroll"><table><thead><tr><th>Coin</th><th>Direction</th><th>Net result</th><th>Fees</th><th>When / why closed</th></tr></thead><tbody>{trades.map(t=><tr key={t.id}><td>{coin(t.symbol)}</td><td>{direction(t.side)}</td><td className={tone(t.netPnl)}>{money(t.netPnl)}</td><td>{money(t.fees)}</td><td>{timeLabel(t.exitTime)}<br/>{reason(t.exitReason)}<Detail><p>Raw reason: {t.exitReason||MISSING}</p><p>Entry {positivePrice(t.entryPrice)} · Exit {positivePrice(t.exitPrice)} · Quantity {number(t.quantity,6)}</p><p>Funding {money(t.funding)} · R {number(t.rMultiple,2)}</p></Detail></td></tr>)}</tbody></table></div>}
    </Card>}
    {tab==="safety"&&<><Card title="Safety alerts" eyebrow="CHECKS">
      {!events?<p>Unable to load alerts. This does not mean everything is safe.</p>:!events.length?<p>No alerts were returned by the last successful check.</p>:events.map(e=><article key={e.id} className="event"><strong>{/unknown|mismatch|reconcil/i.test(`${e.type} ${e.message}`)?"Order needs reconciliation":reason(e.type)}</strong><span className="small">{timeLabel(e.timestamp)} · {e.severity||MISSING} · {e.resolved?"Resolved":"Not confirmed resolved"}</span><Detail><p>{e.message}</p><p>Raw type: {e.type} · Action: {e.actionTaken||MISSING}</p></Detail></article>)}
    </Card><Card title="Engine log"><Detail label="Show technical messages">{!feed?<p>Log unavailable.</p>:feed.map((e,i)=><p key={i}>{timeLabel(e.at)} · {e.symbol||""} · {e.message}</p>)}</Detail></Card></>}
    {tab==="settings"&&<Card title="Risk settings" eyebrow="LIMITS">
      {!config||!settings?<p>Settings unavailable. Reopen this tab after the data loads.</p>:<form className="settings" onSubmit={e=>{e.preventDefault();const b={activeCapitalUsd:Number(settings.active),riskPerTradeUsd:Number(settings.risk),maxTradesPerDay:Number(settings.trades),dailyHardStopUsd:Number(settings.day),weeklyHardStopUsd:Number(settings.week),maxLeverage:Number(settings.lev)};if(Object.values(b).some(x=>!Number.isFinite(x)||x<=0)||b.maxLeverage>5){setNotice("Enter valid positive limits and leverage no higher than 5×.");return;}void action("/config/update",b,`Save these risk limits? ${mode==="real"?"They apply to real-money trading.":""}`);}}>
        {([["active","Allocated capital"],["risk","Planned loss per trade"],["trades","Maximum trades per day"],["day","Daily loss limit"],["week","Weekly loss limit"],["lev","Maximum leverage"]] as const).map(([key,label])=><label key={key}>{label}<input type="number" min={key==="lev"||key==="trades"?1:0.01} max={key==="lev"?5:undefined} step={key==="lev"||key==="trades"?1:"any"} value={settings[key]} onChange={e=>setSettings(v=>v?{...v,[key]:e.target.value}:v)} disabled={!operator||busy} required/></label>)}
        <button className="button primary" type="submit" disabled={!operator||busy}>Save limits</button>
        {!operator&&<p>Sign in as the operator to edit limits.</p>}
      </form>}
    </Card>}
    <footer className="footer">AEGIS · Research and practice. No guarantee of profits. Missing information is never treated as zero.</footer>
  </main>
}
