"use client";
import Link from "next/link";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, ApiError, loginOperator, logoutOperator, operatorSession } from "@/lib/api";
import { feedState, fresh, positionState, tradingMode, unknownOrder, value } from "@/lib/dashboard-state";
import type { Result, TradingMode } from "@/lib/dashboard-state";
import { alertTitle, coin, cohortLabel, direction, engineState, holdLabel, L, MISSING, money, number, percent, positivePrice, reason, ruleCheckLabel, sessionName, strategyDisplay, timeLabel, tournamentStrategyDisplay } from "@/lib/wording";
import type { AttributionData, BotConfig, BotStatus, ClosedTrade, DashboardTab, PlaybookStat, PositionLiveData, RiskEvent, SessionCockpit, SignalFeedEvent, SignalsData, StrategyRadarData, StrategyTruth, Summary, TournamentAPI } from "@/lib/types";

type Data = Partial<{
  summary: Result<Summary>; status: Result<BotStatus>; position: Result<PositionLiveData>;
  signals: Result<SignalsData>; session: Result<SessionCockpit>; events: Result<RiskEvent[]>;
  stats: Result<PlaybookStat[]>; truth: Result<StrategyTruth>; trades: Result<ClosedTrade[]>;
  feed: Result<SignalFeedEvent[]>; config: Result<BotConfig>; radar: Result<StrategyRadarData>;
  tournament: Result<TournamentAPI>; attribution: Result<AttributionData>;
}>;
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
  catch (e) { return { ok: false, error: e instanceof Error ? e.message : "Unable to load.", status: e instanceof ApiError ? e.status : undefined }; }
}
function unwrap<T, K extends string>(r: Result<Record<K, T[]>>, key: K): Result<T[]> {
  if (!r.ok) return r;
  if (!Array.isArray(r.value?.[key])) return { ok: false, error: "Response is incomplete." };
  return { ...r, value: r.value[key] };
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
  return mode === "practice" ? "Simulated orders only." : mode === "demo" ? "Orders will be sent to the Binance Demo exchange." : mode === "real" ? "REAL-MONEY orders will be sent to Binance." : "Trading mode is unknown; real money may be affected.";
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
  const [sessionChecked, setSessionChecked] = useState(false);
  const generation = useRef(0);
  const inFlight = useRef(new Map<string, AbortController>());
  const lastRequested = useRef(new Map<string, number>());
  const modeRef = useRef<TradingMode>("unknown");
  const dirtySettings = useRef(false);
  const refresh = useCallback((force = false) => {
    if (!operator) return;
    const epoch = generation.current;
    function pull<K extends keyof Data>(key: K, fetcher: (signal: AbortSignal) => Promise<Data[K]>) {
      if (inFlight.current.has(key)) return;
      const interval = key === "tournament" ? 60000 : key === "config" || key === "trades" ? 15000 : key === "summary" ? 10000 : POLL_MS;
      if (!force && Date.now() - (lastRequested.current.get(key) ?? 0) < interval - 100) return;
      lastRequested.current.set(key, Date.now());
      const c = new AbortController();
      inFlight.current.set(key, c);
      void fetcher(c.signal).then(result => {
        if (!c.signal.aborted && epoch === generation.current) {
          if (result && !result.ok && result.status === 401) { setOperator(false); setData(null); setNotice("Session expired or operator access is not configured."); }
          else setData(prev => ({ ...prev, [key]: result }));
        }
      }).finally(() => { if (inFlight.current.get(key) === c) inFlight.current.delete(key); });
    }
    pull("summary", signal => read<Summary>("/dashboard/summary", signal));
    pull("status", signal => read<BotStatus>("/status", signal));
    pull("position", signal => read<PositionLiveData>("/position/live", signal));
    pull("signals", signal => read<SignalsData>("/signals", signal));
    pull("events", async signal => {
      const all: RiskEvent[] = [];
      let offset = 0;
      const limit = 100;
      for (;;) {
        const page = await read<{events: RiskEvent[]; total?: number}>(`/risk-events?limit=${limit}&offset=${offset}`, signal);
        if (!page.ok) return page;
        const rows = Array.isArray(page.value?.events) ? page.value.events : [];
        all.push(...rows);
        offset += limit;
        if (!rows.length || all.length >= (page.value.total ?? all.length) || offset > 5000) {
          return { ok: true, value: all, receivedAt: Date.now() };
        }
      }
    });
    pull("config", signal => read<BotConfig>("/config/current", signal));
    if (tab === "overview") {
      pull("session", signal => read<SessionCockpit>("/signals/session", signal));
    }
    if (tab === "strategy") pull("radar", signal => read<StrategyRadarData>("/strategy/radar", signal));
    if (tab === "scorecard") pull("tournament", signal => read<TournamentAPI>("/research/tournament", signal));
    if (tab === "safety") pull("feed", async signal => unwrap(await read<{events: SignalFeedEvent[]}>("/signals/feed", signal), "events"));
    if (tab === "history" && modeRef.current !== "unknown") {
      const requestedMode = modeRef.current;
      pull("trades", async signal => {
        const mode = requestedMode === "practice" ? "paper" : requestedMode === "real" ? "live" : "demo";
        const all: ClosedTrade[] = [];
        let offset = 0;
        const limit = 100;
        for (;;) {
          const page = await read<{trades: ClosedTrade[]; total?: number}>(`/trades/closed?mode=${mode}&limit=${limit}&offset=${offset}`, signal);
          if (!page.ok) return page;
          const rows = Array.isArray(page.value?.trades) ? page.value.trades : [];
          all.push(...rows);
          offset += limit;
          if (!rows.length || all.length >= (page.value.total ?? all.length) || offset > 5000) {
            return { ok: true, value: all, receivedAt: Date.now() };
          }
        }
      });
    }
  }, [operator, tab]);
  useEffect(() => {
    operatorSession().then(setOperator).catch(() => setOperator(false)).finally(() => setSessionChecked(true));
  }, []);
  useEffect(() => {
    void refresh();
    const id = setInterval(() => refresh(), POLL_MS);
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => {
      clearInterval(id); clearInterval(timer); generation.current++;
      inFlight.current.forEach(c => c.abort()); inFlight.current.clear(); lastRequested.current.clear();
    };
  }, [refresh]);

  const status = fresh(data?.status, now) ? data!.status!.value : undefined;
  const summary = fresh(data?.summary, now) ? data!.summary!.value : undefined;
  const signalData = fresh(data?.signals, now) ? data!.signals!.value : undefined;
  const session = fresh(data?.session, now) ? data!.session!.value : undefined;
  const events = fresh(data?.events, now) ? data!.events!.value : undefined;
  const config = fresh(data?.config, now) ? data!.config!.value : undefined;
  const truth = fresh(data?.truth, now) ? data!.truth!.value : undefined;
  const stats = fresh(data?.stats, now) ? data!.stats!.value : undefined;
  const trades = fresh(data?.trades, now) ? data!.trades!.value : undefined;
  const feed = fresh(data?.feed, now) ? data!.feed!.value : undefined;
  const radar = fresh(data?.radar, now) ? data!.radar!.value : undefined;
  const tournament = fresh(data?.tournament, now) ? data!.tournament!.value : undefined;
  const attribution = fresh(data?.attribution, now) ? data!.attribution!.value : undefined;
  const mode = tradingMode(status, summary);
  useEffect(() => {
    if (modeRef.current !== mode) {
      inFlight.current.get("trades")?.abort(); inFlight.current.delete("trades"); lastRequested.current.delete("trades");
      modeRef.current = mode;
      setData(prev => prev ? {...prev, trades: undefined} : prev);
      refresh();
    }
  }, [mode, refresh]);
  const positionFlag = positionState(data?.position, now);
  const ps = (summary && typeof summary.hasOpenPosition === "boolean" && positionFlag !== "unknown" && summary.hasOpenPosition !== (positionFlag === "open")) ? "unknown" : positionFlag;
  const pos = ps === "open" ? value(data?.position)?.position : undefined;
  const health = feedState(signalData?.heartbeat, now);
  const unknown = unknownOrder(events, status?.state);
  const pending = (summary?.unresolvedOrders ?? 0) + (summary?.reconcilingPositions ?? 0);
  const isCore = status?.tradingMode === "core_swing";
  const showExecute = operator && !isCore;
  const canStart = operator && mode !== "unknown" && ps === "none" && events !== undefined && !unknown.active && summary?.safetyVerified === true && pending === 0 && health === "reported-healthy" && status?.tradingEnabled === true && summary?.killSwitchActive === false && summary?.accountVerified === true && (mode === "practice" || mode === "demo" || summary?.reconciliationVerified === true);
  const canEnter = canStart && status?.armed === true;
  const failed = data ? Object.entries(data).filter(([, r]) => r && !r.ok).map(([key]) => key) : [];
  const openPnl = summary?.accountVerified === true ? summary.openPnl : undefined;
  const holdSec = pos?.heldSeconds ?? pos?.holdSec;
  const maxHold = pos?.maxHoldSeconds;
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
    try { await loginOperator(passwordDraft); setOperator(true); setSignInOpen(false); setData(null); setNotice("Operator session active."); }
    catch (err) { setOperator(false); setNotice(err instanceof Error ? err.message : "Sign-in failed."); }
    finally { setPasswordDraft(""); setBusy(false); }
  }
  async function signOut() {
    setBusy(true);
    try { await logoutOperator(); } finally { setOperator(false); setData(null); setSettings(null); dirtySettings.current = false; setBusy(false); setNotice("Signed out."); }
  }
  async function action(path: string, body?: object, confirmation?: string) {
    if (!operator) { setSignInOpen(true); setNotice("Sign in as the operator to use controls. No action was sent."); return; }
    if ((path === "/execute" && !canEnter) || (path === "/bot/start" && !canStart)) { setNotice("Unable to confirm a safe entry. No action was sent."); return; }
    if (confirmation && !window.confirm(confirmation)) return;
    setBusy(true); setNotice("");
    try {
      const res = await api<{ ok?: boolean; message?: string }>(path, { method: "POST", body: body ? JSON.stringify(body) : undefined });
      setNotice(res?.ok === false ? (res.message || "Not done.") : "Request acknowledged. Verify the latest exchange status before assuming it completed.");
      if (path === "/config/update" && res?.ok !== false) { dirtySettings.current = false; setSettings(null); }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) { setOperator(false); setSignInOpen(true); setNotice("Operator session expired or missing. Sign in again; no action was confirmed."); }
      else setNotice(`Cannot confirm the result${err instanceof Error && err.message ? ` (${err.message})` : ""}. Check status before trying again.`);
    } finally { setBusy(false); refresh(true); }
  }
  useEffect(() => {
    if (tab === "settings" && config && !dirtySettings.current) {
      setSettings({ active: String(config.activeCapitalUsd), risk: String(config.riskPerTradeUsd), trades: String(config.configuredMaxTradesPerDay ?? config.maxTradesPerDay), day: String(config.dailyHardStopUsd), week: String(config.weeklyHardStopUsd), lev: String(config.maxLeverage) });
    }
  }, [tab, config]);

  const modeTitle = mode === "practice" ? "Practice money" : mode === "demo" ? "Demo exchange" : mode === "real" ? "Real money connected" : "Trading mode unconfirmed";
  const modeText = mode === "practice" ? "Simulated trades only. No exchange orders." : mode === "demo" ? "Orders go to the Binance Demo exchange. No real money is at risk." : mode === "real" ? "Real money may be at risk. Every control below acts on your Binance account." : "Waiting for verified account status. Treat missing information as unknown, not zero.";
  const report = tournament?.available && tournament.report?.candidates?.length && tournament.report.candidates.every(c => typeof c?.spec?.id === "string" && c.scorecard) ? tournament.report : undefined;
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
    return order.map(k => grouped.get(k)!).sort((a,b) => Number(a.resolved === true) - Number(b.resolved === true) || Date.parse(b.timestamp) - Date.parse(a.timestamp));
  }, [events]);

  if (!sessionChecked || !operator) return <main className="shell auth-shell">
    <div className="brand"><span className="brand-icon">A</span><div><strong>AEGIS</strong><small>Futures workstation</small></div></div>
    <section className="login card"><h1>{sessionChecked ? "Your private workstation" : "Checking session"}</h1><p>Sign in to see your account, positions and risk controls.</p>
    {sessionChecked && <form onSubmit={signIn}><label htmlFor="operator-password">Operator password</label><input id="operator-password" type="password" autoComplete="current-password" value={passwordDraft} onChange={e => setPasswordDraft(e.target.value)} required/><button className="button primary" disabled={busy || !passwordDraft.trim()}>Sign in</button></form>}
    {notice && <p role="status">{notice}</p>}</section>
  </main>;

  return <main className="shell">
    <header className="header">
      <div className="brand"><span className="brand-icon">A</span><div><strong>AEGIS</strong><small>Futures workstation</small></div></div>
      <div className="header-right">
        <button className="button quiet" onClick={() => refresh(true)} disabled={busy}>Refresh</button>
        {operator ? <button className="button quiet" onClick={() => void signOut()} disabled={busy}>Sign out</button> : <button className="button quiet" onClick={() => setSignInOpen(v => !v)}>Operator sign in</button>}
      </div>
    </header>
    {signInOpen && !operator && <section className="login card"><div className="eyebrow">OPERATOR ACCESS</div><h2>Sign in to use controls</h2><p>Viewing is open. Start, pause, kill, entries and settings need an operator session, kept in a secure server cookie. Never enter a Binance API key here.</p><form onSubmit={signIn}><label htmlFor="operator-password">Operator password</label><input id="operator-password" type="password" autoComplete="current-password" value={passwordDraft} onChange={e => setPasswordDraft(e.target.value)} required /><button className="button primary" type="submit" disabled={busy || !passwordDraft.trim()}>Sign in</button></form></section>}
    <section className={`mode-banner mode-${mode}`} aria-live="polite"><div><div className="eyebrow">{L.accountMode}</div><h1>{modeTitle}</h1><p>{modeText}</p></div><span className="badge">{L.dataHealth}: {health === "reported-healthy" ? L.healthy : health === "stale" ? L.stale : health === "unhealthy" ? L.unhealthy : L.unknownHealth}</span></section>
    <nav className="nav" aria-label="Dashboard sections">
      {TABS.map(n => <Link key={n.id} href={n.href} aria-current={tab === n.id ? "page" : undefined} className={tab === n.id ? "nav-active" : ""}>{n.label}</Link>)}
    </nav>
    <div className="actions emergency-controls"><button className="button secondary" disabled={busy} onClick={() => void action("/bot/pause", undefined, "Pause new trades? Existing positions remain open.")}>Pause new trades</button><button className="button danger" disabled={busy} onClick={() => void action("/bot/kill", undefined, `Request emergency stop and close? ${orderWarning(mode)} Verify Binance afterward.`)}>Emergency stop</button></div>

    {(ps === "unknown" || pos?.guardianStatus === "stop_missing" || summary?.killSwitchActive || health !== "reported-healthy") && <section className="warning" role="alert"><strong>{pos?.guardianStatus === "stop_missing" ? "Protective stop missing" : summary?.killSwitchActive ? "Trading stopped" : ps === "unknown" ? "Position not verified" : "Market feed not verified"}</strong><p>Check Binance and the Safety screen. Do not start new trades when the account or feed is uncertain.</p></section>}
    {notice && <div role="status" className="notice">{notice}</div>}
    {(data === null || failed.length > 0 || !status || !summary) && <div role="alert" className="warning">{data === null ? "Loading account and market data…" : `Some information is unavailable or stale. Do not rely on missing values. ${failed.length ? failed.length + " data sections could not be loaded." : ""}`}</div>}
    {status && status.tradingEnabled === false && mode !== "practice" && <div role="status" className="warning">Trading switch is off. The engine scans but will not place exchange orders until <code>AegisTradingEnabled=1</code>.</div>}
    {(unknown.active || pending > 0) && <section role="alert" className="warning strong-warning"><strong>Order or reconciliation status unknown</strong><p>The engine reported an unresolved order, a close still being reconciled, or a mismatch. Journal: {number(summary?.unresolvedOrders)} unresolved orders; {number(summary?.reconcilingPositions)} reconciling positions. Do not place another order until the original status is confirmed.</p>{unknown.event && <Detail><p>{unknown.event.message}</p><p>Reported at {timeLabel(unknown.event.timestamp)}</p></Detail>}</section>}

    {tab === "overview" && <>
      <section className="grid top-grid">
        <Card eyebrow="YOUR MONEY" title="Account equity & cash" className="balance-card">
          <p className="balance-label">Account equity (cash + open profit/loss)</p>
          <div className="balance-value">{money(summary?.accountVerified ? summary.equity : undefined)}</div>
          <div className="small">Last account check: {data?.summary?.ok ? timeLabel(new Date(data.summary.receivedAt).toISOString()) : MISSING}</div><div className="small">{L.allocated}: {money(summary?.allocatedStrategyCapital ?? summary?.activeCapitalUsd)}</div>
          <div className="metrics-grid">
            <Metric label={L.exchangeWallet} v={money(summary?.accountVerified ? (mode === "practice" ? summary.walletBalance : summary.exchangeWalletBalance) : undefined)} />
            <Metric label={L.available} v={money(summary?.accountVerified ? summary.availableMargin : undefined)} />
            <Metric label={L.unrealized} v={ps === "unknown" ? MISSING : money(openPnl)} sign={ps === "unknown" ? undefined : openPnl} />
            <Metric label={mode === "practice" ? L.net : "Exchange net (30 days)"} v={money(mode === "practice" ? (summary?.ledgerVerified ? summary.netPnlAfterFees : undefined) : summary?.incomeVerified ? summary.exchange?.netPnlAfterFees : undefined)} />
          </div>
          <Detail label="Daily results, fees and transfers"><div className="metrics-grid">
            <Metric label={L.today} v={money(summary?.ledgerVerified ? summary.todayPnl : undefined)} />
            <Metric label={L.week} v={money(summary?.ledgerVerified ? summary.weeklyPnl : undefined)} />
            <Metric label={mode === "practice" ? L.fees : "Fees (30 days)"} v={money(mode === "practice" ? (summary?.ledgerVerified ? summary.feesPaid : undefined) : summary?.incomeVerified ? summary.exchange?.feesPaid : undefined)} />
            <Metric label="Funding (30 days)" v={mode === "practice" ? "Not modeled" : money(summary?.incomeVerified ? summary.exchange?.fundingPaid : undefined)} />
            <Metric label="Transfers (30 days)" v={money(summary?.incomeVerified ? summary.depositsTransfers : undefined)} />
            <Metric label="Loss limit used" v={summary?.ledgerVerified && config ? `${money(Math.max(0,-summary.todayPnl))} / ${money(config.dailyHardStopUsd)}` : MISSING} />
          </div></Detail>
        </Card>
        <Card eyebrow="RIGHT NOW" title={ps === "unknown" ? "Unable to confirm open trades" : ps === "none" ? "No open trade" : `${coin(pos?.symbol)} trade open`} className={ps === "unknown" ? "position-card caution" : "position-card"}>
          {ps === "unknown" ? <p>Position information is unavailable or stale. Check the exchange before making a decision.</p> : ps === "none" ? <p>Exchange and local position check report no open trade.</p> : pos && <>
            <div className="position-direction">{direction(pos.side)} · {pos.exchangeVerified ? number(pos.leverage) + "×" : "Leverage unverified"}</div>
            <div className={`trade-pnl ${tone(pos.unrealizedPnl)}`}>{money(pos.exchangeVerified || pos.paper ? pos.unrealizedPnl : undefined)}</div>
            <p className="small">{L.unrealized} · {pos.protectionVerified ? "Stop confirmed" : pos.paper ? "Simulated stop" : "Stop not verified"}</p>
            <div className="metrics-grid">
              <Metric label={L.entry} v={positivePrice(pos.entryPrice)} />
              <Metric label={L.mark} v={positivePrice(pos.markPrice)} />
              <Metric label={L.stop} v={positivePrice(pos.stopPrice)} />
              <Metric label={L.target} v={positivePrice(pos.takeProfitPrice)} />
              <Metric label={L.liq} v={positivePrice(pos.liquidationPrice)} hint={distance === undefined ? "Not supplied by the engine" : `${percent(distance)} from mark`} />
              <Metric label="Planned loss" v={money(pos.riskUsd)} />
            </div>
          </>}
        </Card>
      </section>
      <Card eyebrow="STATUS & CONTROLS" title={engineState(status?.state)}>
        <p>{!canStart && (mode === "real" || ps === "unknown" || pending > 0) ? "Start is locked until safety checks pass. " : ""}{signalData?.heartbeat?.scanStalled ? "Scan heartbeat is stalled." : signalData && health === "reported-healthy" ? `${number(signalData.heartbeat?.symbolsScanned)} coins checked. ${number(signalData.signals?.length)} reported eligible setups.` : "Waiting for reliable strategy information."}</p>
        <div className="metrics-grid compact">
          <Metric label="Scan schedule" v={sessionName(session?.session)} />
          <Metric label={L.risk} v={money(config?.riskPerTradeUsd)} />
          <Metric label={L.tradesToday} v={session ? `${number(session.tradesToday)}${config?.dailyTradeCapActive === false || session.maxTradesPerDay === 0 ? " · Demo uncapped" : " / " + number(session.maxTradesPerDay)}` : MISSING} />
          <Metric label={L.dailyLoss} v={money(config?.dailyHardStopUsd)} />
        </div>
        {operator ? <div className="actions">
          <button className="button primary" disabled={busy || !canStart} onClick={() => void action("/bot/start", undefined, `Start the engine? ${orderWarning(mode)}`)}>Start</button>

        </div> : <div className="actions"><button className="button secondary" onClick={() => setSignInOpen(true)}>Sign in to use controls</button><span className="small">Start, pause and kill require an operator session.</span></div>}
      </Card>
      <Card eyebrow="RECONCILIATION" title="Money check">
        <p>{summary?.reconciliationNote || (summary?.reconciliationVerified ? "Same-period reconciliation available." : summary?.ledgerVerified === false ? "Not verified: some trade records are not bound to this exchange account. Totals below still use the same 30-day window." : "Not verified: the 30-day exchange totals and the closed-trade ledger do not yet match. The difference is shown below and is not hidden.")}</p>
        <div className="metrics-grid compact">
          <Metric label="Earlier test realized" v={money(summary?.incomeVerified ? summary.earlierActivity?.realizedPnl : undefined)} sign={summary?.earlierActivity?.realizedPnl} />
          <Metric label="Earlier test fees" v={money(summary?.incomeVerified ? summary.earlierActivity?.feesPaid : undefined)} />
          <Metric label="Earlier test net" v={money(summary?.incomeVerified ? summary.earlierActivity?.netPnlAfterFees : undefined)} sign={summary?.earlierActivity?.netPnlAfterFees} />
          <Metric label="Strategy-window net" v={money(summary?.incomeVerified ? summary.strategyExchange?.netPnlAfterFees : undefined)} sign={summary?.strategyExchange?.netPnlAfterFees} />
          <Metric label="Open position fees" v={money(summary?.openPositionFees)} />
          <Metric label="Open position funding" v={money(summary?.incomeVerified ? summary.openPositionFunding : undefined)} sign={summary?.openPositionFunding} />
          <Metric label="Leftover fill realized" v={money(summary?.leftoverFillRealized)} sign={summary?.leftoverFillRealized} />
          <Metric label="Leftover fill fees" v={money(summary?.leftoverFillFees)} />
        </div>
        <Detail label="Compare 30-day totals"><div className="metrics-grid compact">
          <Metric label={`Exchange ${L.realized}`} v={money(summary?.incomeVerified ? summary.exchange?.realizedPnl : undefined)} sign={summary?.exchange?.realizedPnl} />
          <Metric label={`Ledger ${L.realized}`} v={money(summary?.ledger ? summary.ledger.realizedPnl : undefined)} sign={summary?.ledger?.realizedPnl} />
          <Metric label={L.reconRealized} v={money(summary?.reconciliation ? summary.reconciliation.realizedPnl : undefined)} sign={summary?.reconciliation?.realizedPnl} />
          <Metric label={L.reconNet} v={money(summary?.reconciliation ? summary.reconciliation.netPnl : undefined)} sign={summary?.reconciliation?.netPnl} />
          <Metric label={`Exchange ${L.fees}`} v={money(summary?.incomeVerified ? summary.exchange?.feesPaid : undefined)} />
          <Metric label={`Ledger ${L.fees}`} v={money(summary?.ledger ? summary.ledger.feesPaid : undefined)} />
          <Metric label={`Exchange ${L.funding}`} v={money(summary?.incomeVerified ? summary.exchange?.fundingPaid : undefined)} />
          <Metric label={`Ledger ${L.funding}`} v={money(summary?.ledger ? summary.ledger.fundingPaid : undefined)} />
          <Metric label="Strategy realized difference" v={money(summary?.strategyReconciliation ? summary.strategyReconciliation.realizedPnl : undefined)} sign={summary?.strategyReconciliation?.realizedPnl} />
          <Metric label="Strategy net difference" v={money(summary?.strategyReconciliation ? summary.strategyReconciliation.netPnl : undefined)} sign={summary?.strategyReconciliation?.netPnl} />
        </div></Detail>
      </Card>
      <Card title="Research & performance"><p>Compare historical strategy tests separately from actual account results. A historical edge is not a forecast.</p><Link className="text-link" href="/scorecard">Open research scorecard</Link></Card>
    </>}

    {tab === "strategy" && <Card title="Market radar">
      <p>Rules met are not the chance of winning. Last engine scan: {timeLabel(signalData?.heartbeat?.lastScanAt)}</p>
      {!radar?.items?.length ? <div className="empty"><strong>{radar ? "Waiting for the first scan" : "Radar unavailable"}</strong><p>{number(radar?.universeSize ?? status?.universeSize)} configured coins. No fresh rows to show yet.</p></div> : <div className="watch-grid">
        {radar.items.map(r => <article key={r.symbol} className="watch-row"><div className="watch-top"><strong>{coin(r.symbol)}</strong><span className="badge">{health !== "reported-healthy" ? "Unverified" : r.blockReason ? "Blocked" : r.triggered ? "Rules met" : "Waiting"}</span></div><p>{strategyDisplay(r.playbook)} · {direction(r.side)}</p><div className="readiness"><span style={{width: `${Math.max(0, Math.min(100, r.readiness || 0))}%`}} /></div><p>{number(r.readiness)} / 100 rule progress</p><p>{reason(r.blockReason || r.waitReason)}</p><small>Next check: {timeLabel(r.nextBarCheck)}</small><Detail label="Rule checks and prices"><p>{cohortLabel(r.cohort)} · {positivePrice(r.price)} · spread {number(r.spreadBps,2)} bps{typeof r.spreadBps === "number" && r.spreadBps > 12 ? " · wide spread" : ""}</p>{(r.ruleChecks || []).map(c => <p key={c.name}>{c.pass ? "Pass" : "Wait"} · {ruleCheckLabel(c.name,c.detail)}: {number(c.value,4)} vs {number(c.target,4)}</p>)}</Detail></article>)}
      </div>}
    </Card>}

    {tab === "scorecard" && <Card title="Strategy research" eyebrow="RESEARCH ONLY">
      {!report ? <><div className="empty"><strong>Research report not available</strong><p>{tournament?.reason || "No complete report has been published."} No performance claim can be made.</p><Detail label="Planned candidates"><p>{scorecardCandidates.map(id => tournamentStrategyDisplay(id)).join(", ")}</p></Detail></div>
      </> : <>
        <p>Historical research only. Generated: {timeLabel(report?.generated_at)}. This is not a recommendation to fund real trading.</p>
        <p className="small">{report?.decision?.rationale || ""}</p>
        <div className="watch-grid">{report.candidates?.map(c => <article className="watch-row" key={c.spec.id}><h3>{tournamentStrategyDisplay(c.spec.id, c.spec.name)}</h3><div className="metrics-grid"><Metric label="Typical ending balance (30 days)" v={money(c.scorecard.median_30d_balance)}/><Metric label="Worst ending balance" v={money(c.scorecard.worst_rolling_30d_balance)}/><Metric label="Trades tested" v={number(c.scorecard.trade_count)}/><Metric label="Net per trade" v={money(c.scorecard.net_profit_per_trade)}/><Metric label="Lost half (historical windows)" v={percent(typeof c.scorecard.freq_lose_half_bankroll === "number" ? c.scorecard.freq_lose_half_bankroll*100 : undefined)}/><Metric label="Drawdown" v={percent(c.scorecard.worst_drawdown_pct)}/></div><p>Holdout: {c.holdout?.status || MISSING}</p><Detail label="Research methodology & uncertainty"><p>5th percentile: {money(c.scorecard.p05_ending_balance)} · confidence interval: {money(c.scorecard.expectancy_ci_low)} to {money(c.scorecard.expectancy_ci_high)} · deflated Sharpe: {number(c.scorecard.deflated_sharpe,3)}</p><p>{(c.rounds || []).map(r => `Round ${r.round}: ${r.status}`).join(" · ") || MISSING}</p><p>Cost assumptions, data periods and independent forward evidence must be inspected in the versioned research report.</p></Detail></article>)}</div>
        <h3>{eliFixedVsTrend()}</h3>
        {!(report?.exit_comparisons || []).length ? <p>No exit comparison rows in this report.</p> : <div className="table-scroll"><table>
          <thead><tr><th>{L.candidate}</th><th>{L.fixedTpTrades}</th><th>{L.fixedTpReturn}</th><th>{L.trendTrades}</th><th>{L.trendReturn}</th><th>{L.chosenExit}</th></tr></thead>
          <tbody>{(report?.exit_comparisons || []).map(e => <tr key={e.candidate}><td>{tournamentStrategyDisplay(e.candidate)}</td><td>{number(e.fixed_tp_trades)}</td><td>{percent(e.fixed_tp_mean_return * 100, 3)}</td><td>{number(e.trend_trades)}</td><td>{percent(e.trend_mean_return * 100, 3)}</td><td>{e.chosen}</td></tr>)}</tbody>
        </table></div>}
      </>}
    </Card>}

    {tab === "position" && <>
      <Card title={ps === "unknown" ? "Position not verified" : ps === "none" ? "No open trade" : `${coin(pos?.symbol)} · ${direction(pos?.side)}`}>
        {ps === "unknown" ? <p>Position data is unavailable, stale or not exchange-verified. Check Binance before acting.</p> : ps === "none" ? <p>The latest verified check reports no open position.</p> : pos && <>
          <div className={`trade-pnl ${tone(pos.unrealizedPnl)}`}>{money(pos.exchangeVerified || pos.paper ? pos.unrealizedPnl : undefined)}</div><p>Open profit / loss · {holdLabel(holdSec)}</p>
          <div className={pos.guardianStatus === "stop_missing" ? "warning strong-warning" : pos.protectionVerified || pos.paper ? "notice" : "warning"}>{pos.guardianStatus === "stop_missing" ? "Protective stop missing" : pos.paper ? "Simulated protection" : pos.protectionVerified ? "Exchange stop confirmed" : "Stop protection not independently verified"}</div>
          <div className="metrics-grid">
            <Metric label={L.entry} v={positivePrice(pos.entryPrice)} /><Metric label={L.mark} v={positivePrice(pos.markPrice)} />
            <Metric label={L.stop} v={positivePrice(pos.stopPrice)} hint="Planned stop" /><Metric label={L.target} v={positivePrice(pos.takeProfitPrice)} hint="Planned target"/>
            <Metric label={L.liq} v={positivePrice(pos.liquidationPrice)} hint={distance === undefined ? "Not verified" : `${percent(distance)} from mark`} />
            <Metric label="Planned loss" v={money(pos.riskUsd)} /><Metric label="Leverage" v={pos.exchangeVerified ? number(pos.leverage) + "×" : MISSING}/><Metric label="Margin type" v={pos.marginType || MISSING}/>
          </div>
          <Detail label="Order details"><p>{strategyDisplay(pos.playbook)} · {pos.side} · {L.qty}: {number(pos.remainingQty,6)}</p><p>Hold limit: {holdLabel(maxHold)} · ADL: {pos.adlVerified ? number(pos.adlQuantile) : MISSING}</p><p>Entry ID: {pos.clientOrderId || MISSING} · SL: {pos.stopOrderId || MISSING} · TP: {pos.targetOrderId || pos.tpOrderId || MISSING}</p></Detail>
        </>}
      </Card><Card title="Account safety"><p>Journal verification: {summary?.safetyVerified ? `${pending} unresolved records` : "unavailable"}. Pausing stops new entries. It does not close an existing trade. After a stop request, verify the exchange position and orders.</p></Card>
    </>}

    {tab === "history" && <Card title={mode === "practice" ? "Practice trades" : "Exchange trade records"} eyebrow="CLOSED TRADES">
      <div className="filters">
        <label>{L.filterCoin}<input value={filterCoin} onChange={e => setFilterCoin(e.target.value)} placeholder="BTC" /></label>
        <label>{L.sortBy}<select value={sortKey} onChange={e => setSortKey(e.target.value as typeof sortKey)}>
          <option value="exitTime">{L.exitTime}</option>
          <option value="netPnl">{L.net}</option>
          <option value="rMultiple">{L.r}</option>
          <option value="holdSeconds">{L.hold}</option>
        </select></label>
      </div>
      {!trades ? <p>Trade history unavailable.</p> : !visibleTrades.length ? <p>{filterCoin ? "No trades match your coin filter." : "No verified closed records were returned."}</p> : <><p className="small">{number(trades.length)} records. Unscoped legacy rows are shown only when provenance cannot be proved.</p><div className="trade-list">{visibleTrades.map(t => <article key={t.id} className="trade-row"><div><strong>{coin(t.symbol)}</strong><span className="small">{direction(t.side)} · {timeLabel(t.exitTime)}</span></div><div><strong className={tone(t.netPnl)}>{money(t.netPnl)}</strong><span className="small">{reason(t.exitReason)}</span></div><Detail label="Fill details"><p>Gross {money(t.grossPnl)} · fees {money(t.fees)} · funding {money(t.funding)} · entry slippage {money(t.slippage)}</p><p>{t.side} · quantity {number(t.quantity,6)} · entry {positivePrice(t.entryPrice)} · exit {positivePrice(t.exitPrice)} · ID {t.id} · {t.environment === "demo" || t.mode === "demo" ? "Demo" : t.mode === "paper" ? "Paper" : t.mode === "unscoped" || !t.environment ? "Unscoped legacy" : t.mode}</p></Detail></article>)}</div></>}

    </Card>}

    {tab === "safety" && <><Card title="Safety alerts" eyebrow="CHECKS">
      {!groupedEvents ? <p>Unable to load alerts. This does not mean everything is safe.</p> : !groupedEvents.length ? <p>No recent alerts returned. This is not proof that all orders and protections are safe.</p> : groupedEvents.map(e => <article key={`${e.id}-${e.title || e.message}`} className="event"><strong>{alertTitle(e)}</strong><span className="small">{timeLabel(e.timestamp)} · {L.severity}: {e.severity || MISSING} · {L.resolved}: {e.resolved ? "yes" : "not confirmed"}{e.count && e.count > 1 ? ` · repeated ${e.count} times` : ""}</span><Detail><p>{e.message}</p><p>Raw type: {e.type} · Action: {e.actionTaken || MISSING}</p></Detail></article>)}
    </Card><Card title={L.engineLog}><Detail label="Show technical messages">{!feed ? <p>Log unavailable.</p> : feed.filter(e => (e.level || "info") !== "debug").map((e, i) => <p key={i}>{timeLabel(e.at)} · {e.level || "info"} · {e.source || "engine"} · {e.symbol || ""} · {e.message}</p>)}</Detail></Card></>}

    {tab === "settings" && <Card title="Risk limits" eyebrow="LIMITS">
      {!config || !settings ? <p>Settings unavailable. Reopen this tab after the data loads.</p> : <form className="settings" onSubmit={e => {
        e.preventDefault();
        const b = { activeCapitalUsd: Number(settings.active), riskPerTradeUsd: Number(settings.risk), maxTradesPerDay: Number(settings.trades), dailyHardStopUsd: Number(settings.day), weeklyHardStopUsd: Number(settings.week), maxLeverage: Number(settings.lev) };
        const tradesOk = Number.isInteger(b.maxTradesPerDay) && b.maxTradesPerDay > 0;
        if (!tradesOk || [b.activeCapitalUsd, b.riskPerTradeUsd, b.dailyHardStopUsd, b.weeklyHardStopUsd, b.maxLeverage].some(x => !Number.isFinite(x) || x <= 0) || !Number.isInteger(b.maxLeverage) || b.maxLeverage > 5 || b.riskPerTradeUsd > b.dailyHardStopUsd || b.dailyHardStopUsd > b.weeklyHardStopUsd || b.weeklyHardStopUsd > b.activeCapitalUsd || mode === "unknown") {
          setNotice("Use positive limits: per-trade loss ≤ daily loss ≤ weekly loss ≤ capital; leverage 1–5×; saved daily trade count at least 1.");
          return;
        }
        void action("/config/update", b, `Save: budget ${money(b.activeCapitalUsd)}, loss per trade ${money(b.riskPerTradeUsd)}, ${b.maxTradesPerDay} trades/day, daily ${money(b.dailyHardStopUsd)}, weekly ${money(b.weeklyHardStopUsd)}, ${b.maxLeverage}×? ${mode === "real" ? "Real-money account." : ""}`);
      }}>
        <p className="small">Active engine limits: {L.maxOpen} = {number(config.maxOpenPositions)}. {L.dailyCap} = {config.dailyTradeCapActive === false || config.maxTradesPerDay === 0 ? "uncapped" : number(config.maxTradesPerDay)}. Saved daily cap: {number(config.configuredMaxTradesPerDay)}. Demo override ends {timeLabel(config.demoSoakUntil)}. Account-mode and saved limits must match before launch.</p>
        {([["active", L.allocated], ["risk", L.risk], ["trades", L.dailyCap], ["day", L.dailyLoss], ["week", L.weeklyLoss], ["lev", L.leverage]] as const).map(([key, label]) => <label key={key}>{label}<input type="number" min={key === "lev" || key === "trades" ? 1 : 0.01} max={key === "lev" ? 5 : undefined} step={key === "lev" || key === "trades" ? 1 : "any"} value={settings[key]} onChange={e => {dirtySettings.current=true; setSettings(v => v ? { ...v, [key]: e.target.value } : v);}} disabled={!operator || busy} required /></label>)}
        <button className="button primary" type="submit" disabled={!operator || busy || mode === "unknown"}>Save limits</button>
        {!operator && <p>Sign in as the operator to edit limits.</p>}
      </form>}
    </Card>}
    <footer className="footer">AEGIS · Research and practice. No guarantee of profits. Missing information is never treated as zero.</footer>
  </main>;
}

function eliFixedVsTrend() {
  return "Fixed TP vs Trend Exit";
}
