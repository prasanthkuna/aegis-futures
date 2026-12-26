"use client";
import Link from "next/link";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, ApiError, loginOperator, logoutOperator, operatorSession } from "@/lib/api";
import { feedState, fresh, positionState, tradingMode, unknownOrder, value } from "@/lib/dashboard-state";
import type { Result, TradingMode } from "@/lib/dashboard-state";
import { alertTitle, coin, cohortLabel, direction, engineState, holdLabel, L, MISSING, money, number, percent, positivePrice, reason, ruleCheckLabel, sessionName, strategy, timeLabel } from "@/lib/wording";
import type { AttributionData, BotConfig, BotStatus, ClosedTrade, DashboardTab, PlaybookStat, PositionLiveData, RiskEvent, SessionCockpit, SignalFeedEvent, SignalsData, StrategyRadarData, StrategyTruth, Summary, TournamentAPI } from "@/lib/types";

type Data = {
  summary: Result<Summary>; status: Result<BotStatus>; position: Result<PositionLiveData>;
  signals: Result<SignalsData>; session: Result<SessionCockpit>; events: Result<RiskEvent[]>;
  stats: Result<PlaybookStat[]>; truth: Result<StrategyTruth>; trades: Result<ClosedTrade[]>;
  feed: Result<SignalFeedEvent[]>; config: Result<BotConfig>; radar: Result<StrategyRadarData>;
  tournament: Result<TournamentAPI>; attribution: Result<AttributionData>;
};
const POLL_MS = 5000;
const TABS: { id: DashboardTab; href: string; label: string }[] = [
  { id: "overview", href: "/", label: L.overview },
  { id: "strategy", href: "/strategy", label: L.radarTab },
  { id: "scorecard", href: "/scorecard", label: L.scorecardTab },
  { id: "position", href: "/position", label: L.positionTab },
  { id: "history", href: "/history", label: L.historyTab },
  { id: "safety", href: "/safety", label: L.safetyTab },
  { id: "settings", href: "/settings", label: L.settingsTab },
];

async function read<T>(path: string, signal?: AbortSignal): Promise<Result<T>> {
  try { return { ok: true, value: await api<T>(path, { signal }), receivedAt: Date.now() }; }
  catch (e) { return { ok: false, error: e instanceof Error ? e.message : "Unable to load." }; }
}
async function load(signal: AbortSignal, tradeMode: string): Promise<Data> {
  const [summary, status, position, signals, session, events, stats, truth, trades, feed, config, radar, tournament, attribution] = await Promise.all([
    read<Summary>("/dashboard/summary", signal), read<BotStatus>("/status", signal), read<PositionLiveData>("/position/live", signal),
    read<SignalsData>("/signals", signal), read<SessionCockpit>("/signals/session", signal), read<{ events: RiskEvent[] }>("/risk-events", signal),
    read<{ stats: PlaybookStat[] }>("/analytics/playbooks", signal), read<StrategyTruth>("/dashboard/strategy-truth", signal),
    read<{ trades: ClosedTrade[] }>(`/trades/closed?mode=${encodeURIComponent(tradeMode)}`, signal),
    read<{ events: SignalFeedEvent[] }>("/signals/feed", signal), read<BotConfig>("/config/current", signal),
    read<StrategyRadarData>("/strategy/radar", signal), read<TournamentAPI>("/research/tournament", signal),
    read<AttributionData>("/dashboard/attribution", signal),
  ]);
  function unwrap<T, K extends string>(r: Result<Record<K, T[]>>, key: K): Result<T[]> {
    if (!r.ok) return r;
    if (!Array.isArray(r.value?.[key])) return { ok: false, error: "Response is incomplete." };
    return { ...r, value: r.value[key] };
  }
  return {
    summary, status, position, signals, session, events: unwrap(events, "events"), stats: unwrap(stats, "stats"),
    truth, trades: unwrap(trades, "trades"), feed: unwrap(feed, "events"), config, radar, tournament, attribution,
  };
}
function tone(n?: number) { return typeof n === "number" ? n > 0 ? "positive" : n < 0 ? "negative" : "" : ""; }
function Metric({ label, v, hint, sign }: { label: string; v: string; hint?: string; sign?: number }) {
  return <div className="metric"><span>{label}</span><strong className={tone(sign)}>{v}</strong>{hint && <small>{hint}</small>}</div>;
}
function Card({ title, eyebrow, children, className = "" }: { title: string; eyebrow?: string; children: React.ReactNode; className?: string }) {
  return <section className={`card ${className}`}>{eyebrow && <div className="eyebrow">{eyebrow}</div>}<h2>{title}</h2>{children}</section>;
}
function Detail({ children, label = "Technical details" }: { children: React.ReactNode; label?: string }) {
  return <details className="detail"><summary>{label}</summary>{children}</details>;
}
function orderWarning(mode: TradingMode) {
  return mode === "practice" ? "Simulated orders only." : mode === "demo" ? "Orders will be sent to the Binance Demo exchange." : mode === "real" ? "REAL-MONEY orders will be sent to Binance." : "The trading mode could not be confirmed.";
}

export default function DashboardApp({ tab }: { tab: DashboardTab }) {
  const [data, setData] = useState<Data | null>(null);
  const [operator, setOperator] = useState(false);
  const [signInOpen, setSignInOpen] = useState(false);
  const [passwordDraft, setPasswordDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [now, setNow] = useState(Date.now());
  const [settings, setSettings] = useState<{ active: string; risk: string; trades: string; day: string; week: string; lev: string } | null>(null);
  const [sortKey, setSortKey] = useState<"exitTime" | "netPnl" | "rMultiple" | "holdSeconds">("exitTime");
  const [filterCoin, setFilterCoin] = useState("");
  const request = useRef<AbortController | null>(null);
  const tradeModeRef = useRef("live");
  const refresh = useCallback(async () => {
    request.current?.abort();
    const c = new AbortController(); request.current = c;
    const result = await load(c.signal, tradeModeRef.current);
    if (c.signal.aborted) return;
    const paper = result.status.ok && result.status.value.paperMode === true;
    tradeModeRef.current = paper ? "paper" : "live";
    setData(result); setNow(Date.now());
  }, []);
  useEffect(() => {
    operatorSession().then(setOperator).catch(() => setOperator(false));
    return () => request.current?.abort();
  }, []);
  useEffect(() => {
    void refresh();
    const id = setInterval(() => void refresh(), POLL_MS);
    const timer = setInterval(() => setNow(Date.now()), 5000);
    return () => { clearInterval(id); clearInterval(timer); request.current?.abort(); };
  }, [refresh]);

  const status = fresh(data?.status, now) ? data!.status.value : undefined;
  const summary = fresh(data?.summary, now) ? data!.summary.value : undefined;
  const signalData = fresh(data?.signals, now) ? data!.signals.value : undefined;
  const session = fresh(data?.session, now) ? data!.session.value : undefined;
  const events = fresh(data?.events, now) ? data!.events.value : undefined;
  const config = fresh(data?.config, now) ? data!.config.value : undefined;
  const truth = fresh(data?.truth, now) ? data!.truth.value : undefined;
  const stats = fresh(data?.stats, now) ? data!.stats.value : undefined;
  const trades = fresh(data?.trades, now) ? data!.trades.value : undefined;
  const feed = fresh(data?.feed, now) ? data!.feed.value : undefined;
  const radar = fresh(data?.radar, now) ? data!.radar.value : undefined;
  const tournament = fresh(data?.tournament, now) ? data!.tournament.value : undefined;
  const attribution = fresh(data?.attribution, now) ? data!.attribution.value : undefined;
  const mode = tradingMode(status, summary);
  const positionFlag = positionState(data?.position, now);
  const ps = (summary && typeof summary.hasOpenPosition === "boolean" && positionFlag !== "unknown" && summary.hasOpenPosition !== (positionFlag === "open")) ? "unknown" : positionFlag;
  const pos = ps === "open" ? value(data?.position)?.position : undefined;
  const health = feedState(signalData?.heartbeat, now);
  const unknown = unknownOrder(events, status?.state);
  const isCore = status?.tradingMode === "core_swing";
  const showExecute = operator && !isCore;
  const canEnter = operator && ps === "none" && events !== undefined && !unknown.active && health === "reported-healthy" && status?.armed === true && status.tradingEnabled === true;
  const failed = data ? Object.entries(data).filter(([, r]) => !r.ok).map(([key]) => key) : [];
  const openPnl = typeof pos?.unrealizedPnl === "number" ? pos.unrealizedPnl : summary?.openPnl;
  const holdSec = pos?.heldSeconds ?? pos?.holdSec;
  const maxHold = pos?.maxHoldSeconds ?? 36 * 3600;
  const distance = pos && typeof pos.liquidationPrice === "number" && pos.liquidationPrice > 0 && pos.markPrice > 0 ? Math.abs(pos.markPrice - pos.liquidationPrice) / pos.markPrice * 100 : undefined;

  const visibleTrades = useMemo(() => {
    const rows = Array.isArray(trades) ? [...trades] : [];
    const filtered = filterCoin ? rows.filter(t => t.symbol.toLowerCase().includes(filterCoin.toLowerCase()) || coin(t.symbol).toLowerCase().includes(filterCoin.toLowerCase())) : rows;
    filtered.sort((a, b) => {
      const av = sortKey === "exitTime" ? Date.parse(a.exitTime || "") : Number(a[sortKey] ?? 0);
      const bv = sortKey === "exitTime" ? Date.parse(b.exitTime || "") : Number(b[sortKey] ?? 0);
      return bv - av;
    });
    return filtered;
  }, [trades, filterCoin, sortKey]);

  async function signIn(e: React.FormEvent) {
    e.preventDefault(); setBusy(true); setNotice("");
    try { await loginOperator(passwordDraft); setOperator(true); setSignInOpen(false); setNotice("Operator session active."); }
    catch (err) { setOperator(false); setNotice(err instanceof Error ? err.message : "Sign-in failed."); }
    finally { setPasswordDraft(""); setBusy(false); }
  }
  async function signOut() {
    setBusy(true);
    try { await logoutOperator(); } finally { setOperator(false); setSettings(null); setBusy(false); setNotice("Signed out."); }
  }
  async function action(path: string, body?: object, confirmation?: string) {
    if (!operator) { setSignInOpen(true); setNotice("Sign in as the operator to use controls. No action was sent."); return; }
    if (path === "/execute" && !canEnter) { setNotice("Unable to confirm a safe entry. No action was sent."); return; }
    if (confirmation && !window.confirm(confirmation)) return;
    setBusy(true); setNotice("");
    try {
      const res = await api<{ ok?: boolean; message?: string }>(path, { method: "POST", body: body ? JSON.stringify(body) : undefined });
      setNotice(res?.message ? `${res.ok === false ? "Not done" : "Done"}: ${res.message}` : "Action acknowledged. Checking the latest status.");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) { setOperator(false); setSignInOpen(true); setNotice("Operator session expired or missing. Sign in again; no action was confirmed."); }
      else setNotice(`Cannot confirm the result${err instanceof Error && err.message ? ` (${err.message})` : ""}. Check status before trying again.`);
    } finally { setBusy(false); await refresh(); }
  }
  useEffect(() => {
    if (tab === "settings" && config && !settings) {
      setSettings({ active: String(config.activeCapitalUsd), risk: String(config.riskPerTradeUsd), trades: String(config.maxTradesPerDay), day: String(config.dailyHardStopUsd), week: String(config.weeklyHardStopUsd), lev: String(config.maxLeverage) });
    }
  }, [tab, config, settings]);

  const modeTitle = mode === "practice" ? "Practice money" : mode === "demo" ? "Demo exchange" : mode === "real" ? "Real money connected" : "Trading mode unconfirmed";
  const modeText = mode === "practice" ? "Simulated trades only. No exchange orders." : mode === "demo" ? "Orders go to the Binance Demo exchange. No real money is at risk." : mode === "real" ? "Real money may be at risk. Every control below acts on your Binance account." : "Waiting for verified account status. Treat missing information as unknown, not zero.";
  const report = tournament?.available ? tournament.report : undefined;
  const scorecardCandidates = tournament?.candidates?.length ? tournament.candidates : ["c1_btc_s4_squeeze", "c2_btc_squeeze_flow", "c3_donchian_4h", "c4_ema200_rsi", "c5_no_trade"];
  const groupedEvents = useMemo(() => {
    if (!events) return undefined;
    const order: string[] = [];
    const grouped = new Map<string, RiskEvent>();
    for (const e of events) {
      const key = `${e.type}|${e.message}|${e.actionTaken || ""}|${e.symbol || ""}|${e.resolved}`;
      const prev = grouped.get(key);
      if (prev) {
        grouped.set(key, { ...prev, count: (prev.count || 1) + (e.count || 1), timestamp: Date.parse(e.timestamp) > Date.parse(prev.timestamp) ? e.timestamp : prev.timestamp });
        continue;
      }
      grouped.set(key, { ...e, count: e.count || 1 });
      order.push(key);
    }
    return order.map(k => grouped.get(k)!);
  }, [events]);

  return <main className="shell">
    <header className="header">
      <div className="brand"><span className="brand-icon">A</span><div><strong>AEGIS</strong><small>Trading research dashboard</small></div></div>
      <div className="header-right">
        <button className="button quiet" onClick={() => void refresh()} disabled={busy}>Refresh</button>
        {operator ? <button className="button quiet" onClick={() => void signOut()} disabled={busy}>Sign out</button> : <button className="button quiet" onClick={() => setSignInOpen(v => !v)}>Operator sign in</button>}
      </div>
    </header>
    {signInOpen && !operator && <section className="login card"><div className="eyebrow">OPERATOR ACCESS</div><h2>Sign in to use controls</h2><p>Viewing is open. Start, pause, kill, entries and settings need an operator session, kept in a secure server cookie. Never enter a Binance API key here.</p><form onSubmit={signIn}><label htmlFor="operator-password">Operator password</label><input id="operator-password" type="password" autoComplete="current-password" value={passwordDraft} onChange={e => setPasswordDraft(e.target.value)} required /><button className="button primary" type="submit" disabled={busy || !passwordDraft.trim()}>Sign in</button></form></section>}
    <section className={`mode-banner mode-${mode}`} aria-live="polite"><div><div className="eyebrow">{L.accountMode}</div><h1>{modeTitle}</h1><p>{modeText}</p></div><span className="badge">{L.dataHealth}: {health === "reported-healthy" ? L.healthy : health === "stale" ? L.stale : health === "unhealthy" ? L.unhealthy : L.unknownHealth}</span></section>
    <nav className="nav" aria-label="Dashboard sections">
      {TABS.map(n => <Link key={n.id} href={n.href} className={tab === n.id ? "nav-active" : ""}>{n.label}</Link>)}
    </nav>
    {notice && <div role="status" className="notice">{notice}</div>}
    {(data === null || failed.length > 0 || !status || !summary) && <div role="alert" className="warning">{data === null ? "Loading account and market data…" : `Some information is unavailable or stale. Do not rely on missing values. ${failed.length ? failed.length + " data sections could not be loaded." : ""}`}</div>}
    {status && status.tradingEnabled === false && mode !== "practice" && <div role="status" className="warning">Trading switch is off. The engine scans but will not place exchange orders until <code>AegisTradingEnabled=1</code>.</div>}
    {unknown.active && <section role="alert" className="warning strong-warning"><strong>Order or reconciliation status unknown</strong><p>The engine reported an unresolved order, a close still being reconciled, or a mismatch. Do not place another order until the original status is confirmed.</p>{unknown.event && <Detail><p>{unknown.event.message}</p><p>Reported at {timeLabel(unknown.event.timestamp)}</p></Detail>}</section>}

    {tab === "overview" && <>
      <section className="grid top-grid">
        <Card eyebrow="YOUR MONEY" title={mode === "practice" ? "Practice Account (simulated paper balances)" : "Account Overview (wallet cash vs allocated strategy capital)"} className="balance-card">
          <p className="balance-label">{L.exchangeWallet}</p>
          <div className="balance-value">{money(summary?.exchangeWalletBalance ?? summary?.walletBalance ?? summary?.accountBalance)}</div>
          <div className="small">{L.allocated}: {money(summary?.allocatedStrategyCapital ?? summary?.activeCapitalUsd)} · target $1,000 (not a forecast)</div>
          <div className="metrics-grid">
            <Metric label={L.unrealized} v={ps === "unknown" ? MISSING : money(openPnl)} sign={ps === "unknown" ? undefined : openPnl} />
            <Metric label={L.net} v={money(summary?.ledger?.netPnlAfterFees ?? summary?.netPnlAfterFees)} sign={summary?.ledger?.netPnlAfterFees ?? summary?.netPnlAfterFees} />
            <Metric label={L.today} v={money(summary?.ledger?.todayPnl ?? summary?.todayPnl)} sign={summary?.ledger?.todayPnl ?? summary?.todayPnl} />
            <Metric label={L.week} v={money(summary?.ledger?.weeklyPnl ?? summary?.weeklyPnl)} sign={summary?.ledger?.weeklyPnl ?? summary?.weeklyPnl} />
            <Metric label={L.fees} v={money(summary?.ledger?.feesPaid ?? summary?.feesPaid)} />
            <Metric label={L.funding} v={mode === "practice" ? "Not modeled in practice" : money(summary?.ledger?.fundingPaid ?? summary?.fundingPaid)} />
            <Metric label={L.available} v={money(summary?.availableMargin)} />
            <Metric label={L.drawdown} v={money(summary?.currentDrawdown)} />
          </div>
        </Card>
        <Card eyebrow="RIGHT NOW" title={ps === "unknown" ? "Unable to confirm open trades" : ps === "none" ? "No open trade" : `${coin(pos?.symbol)} trade open`} className={ps === "unknown" ? "position-card caution" : "position-card"}>
          {ps === "unknown" ? <p>Position information is unavailable or stale. Check the exchange before making a decision.</p> : ps === "none" ? <p>No position is reported by the latest successful position check.</p> : pos && <>
            <div className="position-direction">{direction(pos.side)} · {number(pos.leverage)}× {L.leverage}</div>
            <div className={`trade-pnl ${tone(pos.unrealizedPnl)}`}>{money(pos.unrealizedPnl)}</div>
            <p className="small">{L.unrealized}</p>
            <div className="metrics-grid">
              <Metric label={L.entry} v={positivePrice(pos.entryPrice)} />
              <Metric label={L.mark} v={positivePrice(pos.markPrice)} />
              <Metric label={L.stop} v={positivePrice(pos.stopPrice)} />
              <Metric label={L.target} v={positivePrice(pos.takeProfitPrice)} />
              <Metric label={L.liq} v={positivePrice(pos.liquidationPrice)} hint={distance === undefined ? "Not supplied by the engine" : `${percent(distance)} from mark`} />
              <Metric label={L.r} v={number(pos.currentR ?? pos.rMultiple, 2)} />
            </div>
          </>}
        </Card>
      </section>
      <Card eyebrow="RECONCILIATION" title="Exchange vs Ledger (compare exchange totals with the bot's own books)">
        <div className="metrics-grid compact">
          <Metric label={`Exchange ${L.realized}`} v={money(summary?.exchange?.realizedPnl)} sign={summary?.exchange?.realizedPnl} />
          <Metric label={`Ledger ${L.realized}`} v={money(summary?.ledger?.realizedPnl)} sign={summary?.ledger?.realizedPnl} />
          <Metric label={L.reconRealized} v={money(summary?.reconciliation?.realizedPnl)} sign={summary?.reconciliation?.realizedPnl} />
          <Metric label={L.reconNet} v={money(summary?.reconciliation?.netPnl)} sign={summary?.reconciliation?.netPnl} />
          <Metric label={`Exchange ${L.fees}`} v={money(summary?.exchange?.feesPaid)} />
          <Metric label={`Ledger ${L.fees}`} v={money(summary?.ledger?.feesPaid)} />
          <Metric label={`Exchange ${L.funding}`} v={money(summary?.exchange?.fundingPaid)} />
          <Metric label={`Ledger ${L.funding}`} v={money(summary?.ledger?.fundingPaid)} />
        </div>
      </Card>
      <Card eyebrow="STATUS & CONTROLS" title={engineState(status?.state)}>
        <p>{signalData && health === "reported-healthy" ? `${number(signalData.heartbeat?.symbolsScanned)} coins checked. ${number(signalData.signals?.length)} reported eligible setups.` : "Waiting for reliable strategy information."}</p>
        <div className="metrics-grid compact">
          <Metric label={sessionName(session?.session)} v={sessionName(session?.session)} hint="Engine time band, not verified exchange hours" />
          <Metric label={L.risk} v={money(config?.riskPerTradeUsd)} />
          <Metric label={L.tradesToday} v={session ? `${number(session.tradesToday)} of ${config?.dailyTradeCapActive === false || session.maxTradesPerDay === 0 ? "uncapped" : number(session.maxTradesPerDay)}` : MISSING} />
          <Metric label={L.dailyLoss} v={money(config?.dailyHardStopUsd)} />
        </div>
        {operator ? <div className="actions">
          <button className="button primary" disabled={busy || unknown.active || ps === "unknown"} onClick={() => void action("/bot/start", undefined, `Start the engine? ${orderWarning(mode)}`)}>Start</button>
          <button className="button secondary" disabled={busy} onClick={() => void action("/bot/pause", undefined, "Pause new trades? Existing positions and their stops stay open.")}>Pause new trades</button>
          <button className="button danger" disabled={busy} onClick={() => void action("/bot/kill", undefined, `Activate the kill switch and close Aegis-owned positions? ${orderWarning(mode)}`)}>Kill switch: stop & close</button>
        </div> : <div className="actions"><button className="button secondary" onClick={() => setSignInOpen(true)}>Sign in to use controls</button><span className="small">Start, pause and kill require an operator session.</span></div>}
      </Card>
      <Card eyebrow="RESULTS" title="Which strategies are working?">
        <div className="metrics-grid compact">
          <Metric label={L.trades} v={number(truth?.closedTradeCount)} />
          <Metric label={L.winRate} v={truth && truth.closedTradeCount > 0 ? percent(typeof truth.winRate === "number" ? truth.winRate * 100 : undefined) : MISSING} />
          <Metric label={L.netTrade} v={truth && truth.closedTradeCount > 0 ? money(truth.expectancyAfterFees) : MISSING} />
          <Metric label={L.profitFactor} v={truth && truth.closedTradeCount > 0 ? number(truth.profitFactor, 2) : MISSING} />
        </div>
        {!stats ? <p>Strategy results unavailable.</p> : !stats.length ? <p>No completed strategy results have been recorded yet.</p> : <div className="watch-grid">{stats.map(s => <article key={s.playbook} className="watch-row"><h3>{strategy(s.playbook)[0]}</h3><p>{number(s.trades)} trades · {s.trades > 0 ? percent(typeof s.winRate === "number" ? s.winRate * 100 : undefined) : MISSING} winners</p><strong className={tone(s.netPnl)}>{money(s.netPnl)}</strong></article>)}</div>}
      </Card>
    </>}

    {tab === "strategy" && <Card title="Live Strategy & Signal Radar (one row per coin with live rule checks)" eyebrow="ONE ROW PER COIN">
      {!radar?.items?.length ? <p>Radar rows are unavailable or the engine has not published a scan yet.</p> : <div className="table-scroll"><table>
        <thead><tr>
          <th>{L.coin}</th><th>{L.playbook}</th><th>{L.cohort}</th><th>{L.readiness}</th><th>{L.ruleChecks}</th>
          <th>{L.volume}</th><th>{L.spread}</th><th>{L.atr}</th><th>{L.blockWait}</th><th>{L.nextBar}</th>
        </tr></thead>
        <tbody>{radar.items.map(r => <tr key={r.symbol}>
          <td>{coin(r.symbol)}<div className="small">{positivePrice(r.price)}</div></td>
          <td>{strategy(r.playbook)[0]}</td>
          <td>{cohortLabel(r.cohort)}</td>
          <td>{number(r.readiness)} / 100</td>
          <td>{(r.ruleChecks || []).map(c => <div key={c.name} className="small">{c.pass ? "Pass (rule met)" : "Wait (rule not met yet)"} · {ruleCheckLabel(c.name, c.detail)}: {number(c.value, 4)} vs {number(c.target, 4)}</div>)}</td>
          <td>{number(r.quoteVolume24h, 0)}</td>
          <td>{number(r.spreadBps, 2)}</td>
          <td>{number(r.atr, 4)}</td>
          <td>{reason(r.blockReason || r.waitReason)}</td>
          <td>{timeLabel(r.nextBarCheck)}</td>
        </tr>)}</tbody>
      </table></div>}
      {showExecute && <p className="small">Manual execute stays available only outside core-swing mode.</p>}
    </Card>}

    {tab === "scorecard" && <Card title="Tournament & Backtest Scorecard (research survival results, never a live forecast)" eyebrow="RESEARCH ONLY">
      {!tournament || !tournament.available ? <>
        <p>{tournament?.reason || "No tournament report has been generated yet. Numbers stay blank until a real report file exists."}</p>
        <p className="small">Candidates reserved by the protocol: {scorecardCandidates.join(", ")}. Numbers stay blank until a real report file exists.</p>
        <p>{L.decision}: {MISSING}</p>
        <div className="metrics-grid compact">
          <Metric label={L.growth} v={MISSING} /><Metric label={L.median30} v={MISSING} /><Metric label={L.p05} v={MISSING} /><Metric label={L.worst30} v={MISSING} />
          <Metric label={L.p1k} v={MISSING} /><Metric label={L.pHalf} v={MISSING} /><Metric label={L.drawdown} v={MISSING} /><Metric label={L.dsr} v={MISSING} />
        </div>
        <div className="table-scroll"><table>
          <thead><tr>
            <th>{L.candidate}</th><th>{L.growth}</th><th>{L.median30}</th><th>{L.p05}</th><th>{L.worst30}</th>
            <th>{L.p1k}</th><th>{L.pHalf}</th><th>{L.drawdown}</th><th>{L.trades}</th><th>{L.netTrade}</th>
            <th>{L.ci}</th><th>{L.dsr}</th><th>{L.knockout}</th><th>{L.holdout}</th>
          </tr></thead>
          <tbody>{scorecardCandidates.map(id => <tr key={id}>
            <td>{id}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td>
            <td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td>
            <td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td>
          </tr>)}</tbody>
        </table></div>
        <h3>{eliFixedVsTrend()}</h3>
        <div className="table-scroll"><table>
          <thead><tr><th>{L.candidate}</th><th>{L.fixedTpTrades}</th><th>{L.fixedTpReturn}</th><th>{L.trendTrades}</th><th>{L.trendReturn}</th><th>{L.chosenExit}</th></tr></thead>
          <tbody>{scorecardCandidates.map(id => <tr key={`exit-${id}`}><td>{id}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td><td>{MISSING}</td></tr>)}</tbody>
        </table></div>
      </> : <>
        <p>{L.decision}: {report?.decision?.funding_recommendation || tournament.decision || MISSING}</p>
        <p className="small">{report?.decision?.rationale || ""}</p>
        <div className="table-scroll"><table>
          <thead><tr>
            <th>{L.candidate}</th><th>{L.growth}</th><th>{L.median30}</th><th>{L.p05}</th><th>{L.worst30}</th>
            <th>{L.p1k}</th><th>{L.pHalf}</th><th>{L.drawdown}</th><th>{L.trades}</th><th>{L.netTrade}</th>
            <th>{L.ci}</th><th>{L.dsr}</th><th>{L.knockout}</th><th>{L.holdout}</th>
          </tr></thead>
          <tbody>{(report?.candidates || []).map(c => <tr key={c.spec.id}>
            <td>{c.spec.id}<div className="small">{c.spec.name}</div></td>
            <td>{percent(c.scorecard?.conservative_growth_30d_pct)}</td>
            <td>{money(c.scorecard?.median_30d_balance)}</td>
            <td>{money(c.scorecard?.p05_ending_balance)}</td>
            <td>{money(c.scorecard?.worst_rolling_30d_balance)}</td>
            <td>{percent(typeof c.scorecard?.freq_reach_1000_before_250 === "number" ? c.scorecard.freq_reach_1000_before_250 * 100 : undefined)}</td>
            <td>{percent(typeof c.scorecard?.freq_lose_half_bankroll === "number" ? c.scorecard.freq_lose_half_bankroll * 100 : undefined)}</td>
            <td>{percent(c.scorecard?.worst_drawdown_pct)}</td>
            <td>{number(c.scorecard?.trade_count)}</td>
            <td>{money(c.scorecard?.net_profit_per_trade)}</td>
            <td>{money(c.scorecard?.expectancy_ci_low)} … {money(c.scorecard?.expectancy_ci_high)}</td>
            <td>{number(c.scorecard?.deflated_sharpe, 3)}</td>
            <td>{(c.rounds || []).map(r => `R${r.round} ${r.status}`).join(" · ") || MISSING}</td>
            <td>{c.holdout?.status || MISSING}</td>
          </tr>)}</tbody>
        </table></div>
        <h3>{eliFixedVsTrend()}</h3>
        {!(report?.exit_comparisons || []).length ? <p>No exit comparison rows in this report.</p> : <div className="table-scroll"><table>
          <thead><tr><th>{L.candidate}</th><th>{L.fixedTpTrades}</th><th>{L.fixedTpReturn}</th><th>{L.trendTrades}</th><th>{L.trendReturn}</th><th>{L.chosenExit}</th></tr></thead>
          <tbody>{(report?.exit_comparisons || []).map(e => <tr key={e.candidate}><td>{e.candidate}</td><td>{number(e.fixed_tp_trades)}</td><td>{percent(e.fixed_tp_mean_return * 100, 3)}</td><td>{number(e.trend_trades)}</td><td>{percent(e.trend_mean_return * 100, 3)}</td><td>{e.chosen}</td></tr>)}</tbody>
        </table></div>}
      </>}
    </Card>}

    {tab === "position" && <>
      <Card eyebrow="LIVE POSITION" title={ps === "open" ? `${coin(pos?.symbol)} attribution` : "No open trade"}>
        {ps !== "open" || !pos ? <p>No live position to attribute.</p> : <>
          <p>{strategy(pos.thesis || pos.playbook)[0]} · {strategy(pos.thesis || pos.playbook)[1]}</p>
          <div className="metrics-grid">
            <Metric label={L.entry} v={positivePrice(pos.entryPrice)} />
            <Metric label={L.mark} v={positivePrice(pos.markPrice)} />
            <Metric label={L.stop} v={positivePrice(pos.stopPrice)} />
            <Metric label={L.target} v={positivePrice(pos.takeProfitPrice)} />
            <Metric label={L.liq} v={positivePrice(pos.liquidationPrice)} />
            <Metric label={L.unrealized} v={money(pos.unrealizedPnl)} sign={pos.unrealizedPnl} />
            <Metric label={L.r} v={number(pos.currentR ?? pos.rMultiple, 2)} />
            <Metric label={L.peakR} v={number(pos.peakR, 2)} />
            <Metric label={L.hold} v={holdLabel(holdSec)} hint={`${L.holdCap}: ${holdLabel(maxHold)}`} />
            <Metric label={L.adl} v={typeof pos.adlQuantile === "number" && pos.adlQuantile > 0 ? String(pos.adlQuantile) : MISSING} />
            <Metric label={L.clientId} v={pos.clientOrderId || MISSING} />
            <Metric label={L.stopId} v={pos.stopOrderId ? String(pos.stopOrderId) : MISSING} />
            <Metric label={L.tpId} v={(pos.targetOrderId || pos.tpOrderId) ? String(pos.targetOrderId || pos.tpOrderId) : MISSING} />
            <Metric label={L.qty} v={number(pos.remainingQty, 6)} />
          </div>
        </>}
      </Card>
      <Card title="Exchange vs Ledger Reconciliation (exchange totals minus ledger totals)" eyebrow="TOTALS">
        <div className="metrics-grid compact">
          <Metric label={`Exchange ${L.realized}`} v={money(attribution?.exchange?.realizedPnl ?? summary?.exchange?.realizedPnl)} />
          <Metric label={`Ledger ${L.realized}`} v={money(attribution?.ledger?.realizedPnl ?? summary?.ledger?.realizedPnl)} />
          <Metric label={L.reconFees} v={money(attribution?.reconciliation?.feesPaid ?? summary?.reconciliation?.feesPaid)} />
          <Metric label={L.reconFunding} v={money(attribution?.reconciliation?.fundingPaid ?? summary?.reconciliation?.fundingPaid)} />
        </div>
      </Card>
      <section className="grid top-grid">
        <Card title={L.coreRollup} eyebrow="COHORT">
          <div className="metrics-grid">
            <Metric label={L.trades} v={number(attribution?.coreValidated?.trades)} />
            <Metric label={L.net} v={money(attribution?.coreValidated?.netPnl)} sign={attribution?.coreValidated?.netPnl} />
            <Metric label={L.fees} v={money(attribution?.coreValidated?.fees)} />
            <Metric label={L.funding} v={money(attribution?.coreValidated?.funding)} />
            <Metric label={L.r} v={number(attribution?.coreValidated?.avgR, 2)} />
          </div>
        </Card>
        <Card title={L.soakRollup} eyebrow="COHORT">
          <div className="metrics-grid">
            <Metric label={L.trades} v={number(attribution?.demoSoak?.trades)} />
            <Metric label={L.net} v={money(attribution?.demoSoak?.netPnl)} sign={attribution?.demoSoak?.netPnl} />
            <Metric label={L.fees} v={money(attribution?.demoSoak?.fees)} />
            <Metric label={L.funding} v={money(attribution?.demoSoak?.funding)} />
            <Metric label={L.r} v={number(attribution?.demoSoak?.avgR, 2)} />
          </div>
        </Card>
      </section>
    </>}

    {tab === "history" && <Card title="Trade History (closed trades for the current mode only)" eyebrow="CLOSED TRADES">
      <div className="filters">
        <label>{L.filterCoin}<input value={filterCoin} onChange={e => setFilterCoin(e.target.value)} placeholder="BTC" /></label>
        <label>{L.sortBy}<select value={sortKey} onChange={e => setSortKey(e.target.value as typeof sortKey)}>
          <option value="exitTime">{L.exitTime}</option>
          <option value="netPnl">{L.net}</option>
          <option value="rMultiple">{L.r}</option>
          <option value="holdSeconds">{L.hold}</option>
        </select></label>
      </div>
      {!trades ? <p>Trade history unavailable.</p> : !visibleTrades.length ? <p>No closed trades were reported for this mode.</p> : <div className="table-scroll"><table>
        <thead><tr>
          <th>{L.coin}</th><th>{L.direction}</th><th>{L.playbook}</th><th>{L.gross}</th><th>{L.fees}</th><th>{L.funding}</th>
          <th>{L.slippage}</th><th>{L.net}</th><th>{L.r}</th><th>{L.hold}</th><th>{L.closedWhen}</th>
        </tr></thead>
        <tbody>{visibleTrades.map(t => <tr key={t.id}>
          <td>{coin(t.symbol)}</td><td>{direction(t.side)}</td><td>{strategy(t.playbook)[0]}</td>
          <td className={tone(t.grossPnl)}>{money(t.grossPnl)}</td><td>{money(t.fees)}</td><td>{money(t.funding)}</td>
          <td>{typeof t.slippage === "number" ? money(t.slippage) : MISSING}</td>
          <td className={tone(t.netPnl)}>{money(t.netPnl)}</td><td>{number(t.rMultiple, 2)}</td><td>{holdLabel(t.holdSeconds)}</td>
          <td>{timeLabel(t.exitTime)}<br />{reason(t.exitReason)}</td>
        </tr>)}</tbody>
      </table></div>}
    </Card>}

    {tab === "safety" && <><Card title="Safety Alerts (guardian and risk events, grouped when repeated)" eyebrow="CHECKS">
      {!groupedEvents ? <p>Unable to load alerts. This does not mean everything is safe.</p> : !groupedEvents.length ? <p>No alerts were returned by the last successful check.</p> : groupedEvents.map(e => <article key={`${e.id}-${e.title || e.message}`} className="event"><strong>{alertTitle(e)}</strong><span className="small">{timeLabel(e.timestamp)} · {L.severity}: {e.severity || MISSING} · {L.resolved}: {e.resolved ? "yes" : "not confirmed"}{e.count && e.count > 1 ? ` · repeated ${e.count} times` : ""}</span><Detail><p>{e.message}</p><p>Raw type: {e.type} · Action: {e.actionTaken || MISSING}</p></Detail></article>)}
    </Card><Card title={L.engineLog}><Detail label="Show technical messages">{!feed ? <p>Log unavailable.</p> : feed.map((e, i) => <p key={i}>{timeLabel(e.at)} · {e.level || "info"} · {e.source || "engine"} · {e.symbol || ""} · {e.message}</p>)}</Detail></Card></>}

    {tab === "settings" && <Card title="Risk Settings (limits the engine is actually using)" eyebrow="LIMITS">
      {!config || !settings ? <p>Settings unavailable. Reopen this tab after the data loads.</p> : <form className="settings" onSubmit={e => {
        e.preventDefault();
        const b = { activeCapitalUsd: Number(settings.active), riskPerTradeUsd: Number(settings.risk), maxTradesPerDay: Number(settings.trades), dailyHardStopUsd: Number(settings.day), weeklyHardStopUsd: Number(settings.week), maxLeverage: Number(settings.lev) };
        const tradesOk = Number.isFinite(b.maxTradesPerDay) && (b.maxTradesPerDay > 0 || (config.testnet === true && b.maxTradesPerDay === 0));
        if (!tradesOk || [b.activeCapitalUsd, b.riskPerTradeUsd, b.dailyHardStopUsd, b.weeklyHardStopUsd, b.maxLeverage].some(x => !Number.isFinite(x) || x <= 0) || b.maxLeverage > 5) {
          setNotice("Enter valid positive limits and leverage no higher than 5×. Demo may use 0 for an uncapped daily trade count.");
          return;
        }
        void action("/config/update", b, `Save these risk limits? ${mode === "real" ? "They apply to real-money trading." : ""}`);
      }}>
        <p className="small">Active engine limits: {L.maxOpen} = {number(config.maxOpenPositions)}. {L.dailyCap} = {config.dailyTradeCapActive === false || config.maxTradesPerDay === 0 ? "uncapped" : number(config.maxTradesPerDay)}. Saving cannot raise max open positions above 1 or disable mainnet daily caps.</p>
        {([["active", L.allocated], ["risk", L.risk], ["trades", L.dailyCap], ["day", L.dailyLoss], ["week", L.weeklyLoss], ["lev", L.leverage]] as const).map(([key, label]) => <label key={key}>{label}<input type="number" min={key === "trades" && config.testnet ? 0 : key === "lev" || key === "trades" ? 1 : 0.01} max={key === "lev" ? 5 : undefined} step={key === "lev" || key === "trades" ? 1 : "any"} value={settings[key]} onChange={e => setSettings(v => v ? { ...v, [key]: e.target.value } : v)} disabled={!operator || busy} required /></label>)}
        <button className="button primary" type="submit" disabled={!operator || busy}>Save limits</button>
        {!operator && <p>Sign in as the operator to edit limits.</p>}
      </form>}
    </Card>}
    <footer className="footer">AEGIS · Research and practice. No guarantee of profits. Missing information is never treated as zero.</footer>
  </main>;
}

function eliFixedVsTrend() {
  return "Fixed TP vs Trend Exit (locked profit target compared with riding the move)";
}
