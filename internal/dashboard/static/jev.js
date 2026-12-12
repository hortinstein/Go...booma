"use strict";
// Jev view (Live section): the context harness (internal/jev, cmd/jevbot).
// What each player would be asked now, the decisions made, their
// screenshots and what they cost.

const JV = {timer: 0, sel: 0};

const usd = v => v >= 1 ? `$${v.toFixed(2)}` : v >= 0.01 ? `$${v.toFixed(3)}` : `$${(v || 0).toFixed(5)}`;

async function renderJev() {
  const [d, snap] = await Promise.all([(await fetch("/api/jev/decisions?limit=40")).json(), (await fetch("/api/snapshot")).json()]);
  const t = d.totals || {};
  const hours = t.first && t.last ? Math.max((new Date(t.last) - new Date(t.first)) / 3.6e6, 1 / 60) : 0;
  const perHour = hours ? t.cost_usd / hours : 0, perDec = t.asked ? t.cost_usd / t.asked : 0;
  const tokPerDec = t.asked ? t.tokens / t.asked : 0;
  $("jv-tiles").innerHTML = [
    ovTile("Decisions", ovNum(t.decisions), `${ovNum(t.asked)} asked · ${Object.entries(t.by || {}).map(([k, v]) => `${v} ${esc(k)}`).join(" · ") || "none yet"}`),
    ovTile("Input tokens", ovNum(t.tokens), t.asked ? `≈ ${ovNum(Math.round(tokPerDec))} a decision` : "Jev's output is free"),
    ovTile("Spent on Jev", usd(t.cost_usd), `at $${d.price_per_mtok} per million input tokens`),
    ovTile("Per decision", usd(perDec), perHour ? `≈ ${usd(perHour)} an hour at this pace` : "stand-in decisions cost nothing"),
    ovTile("A 100-hour run", usd(tokPerDec * d.price_per_mtok / 1e6 * 240 * 100), "at 4 decisions a minute and this many tokens each"),
  ].join("");
  const ps = (snap.players || []).filter(p => p.stage === "game");
  if (!ps.some(p => p.session_id === JV.sel)) JV.sel = ps.length ? ps[0].session_id : 0;
  $("jv-players").innerHTML = ps.length ? ps.map(p => `<button class="btn ${p.session_id === JV.sel ? "" : "sec2"} small" onclick="JV.sel=${p.session_id};renderJev()">${esc(p.name)}</button>`).join(" ")
    : `<span class="sub">no one is in a game</span>`;
  if (JV.sel) {
    const r = await fetch(`/api/jev/${JV.sel}`);
    const c = r.ok ? await r.json() : null;
    if (!c) $("jv-now").innerHTML = `<div class="empty">player left</div>`;
    else if (!c.context.playable) $("jv-now").innerHTML = `<div class="empty">Not asked: ${esc(c.context.why)}</div>`;
    else $("jv-now").innerHTML = `<div class="sub">${c.context.options.length} options · ≈ ${ovNum(c.estimated_tokens)} tokens · ≈ ${usd(c.estimated_cost_usd)} to ask · facts ${esc(c.context.facts)}</div>
      ${jvOptions(c.context.options)}
      <details style="margin-top:8px"><summary class="sub">state sent to Jev</summary><pre class="mono jv-pre">${esc(JSON.stringify(c.context.state, null, 1))}</pre></details>`;
  } else $("jv-now").innerHTML = "";
  const list = (d.decisions || []).slice().reverse();
  $("jv-list").innerHTML = list.length ? list.map(x => `<div class="jv-dec">
      ${x.screenshot ? `<a href="/api/jev/shots/${encodeURIComponent(x.screenshot)}" target="_blank"><img src="/api/jev/shots/${encodeURIComponent(x.screenshot)}" loading="lazy" alt=""></a>` : `<div class="jv-noshot">no screenshot</div>`}
      <div><b>${esc(x.name)}</b> <span class="sub">${new Date(x.time).toLocaleTimeString()} · ${esc(x.by)} · ${x.latency_ms} ms · ${ovNum(x.tokens)} tokens${x.estimated ? " (est.)" : ""} · ${usd(x.cost_usd)}</span>
        ${x.error ? `<div style="color:var(--bad)">${esc(x.error)}</div>` : `<div>picked <b>${esc(x.choice)}</b>${x.taken && x.taken !== x.choice ? `, took <b>${esc(x.taken)}</b>` : ""}${x.outcome ? ` → <span class="sub">${esc(x.outcome)}</span>` : ""}</div>`}
        ${jvOptions(x.options, x.probabilities, x.choice)}</div></div>`).join("")
    : `<div class="empty">No decisions yet. Run <code>go run ./cmd/jevbot -player NAME -dry-run</code> (stand-in, free) or with <code>TYPESAFE_API_KEY</code> set.</div>`;
}

function jvOptions(opts, probs, choice) {
  return `<div class="jv-opts">${(opts || []).map(o => {
    const p = probs ? probs[o.key] || 0 : null;
    return `<div class="jv-opt${o.key === choice ? " pick" : ""}" title="${esc(o.description)}"><span class="mono">${esc(o.key)}</span>
      ${p === null ? `<span class="sub jv-desc">${esc(o.description)}</span>` : `<span class="ov-track"><i style="width:${p * 100}%"></i></span><span class="ov-val">${p.toFixed(2)}</span>`}</div>`;
  }).join("")}</div>`;
}

document.addEventListener("tabchange", e => {
  clearInterval(JV.timer); JV.timer = 0;
  if (e.detail === "jev") { renderJev(); JV.timer = setInterval(renderJev, 3000); }
});
