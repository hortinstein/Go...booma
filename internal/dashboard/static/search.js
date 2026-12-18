"use strict";
// Header search: find a player by name or guild card number, then jump to
// them online, their saved character, the recorded games they were in, or
// the drops they made or picked up. Press / to focus it.

const SQ = {stats: null, games: null, at: 0, loading: null, sel: 0, hits: []};

// sqLoad fetches saved characters and recordings, at most every 30 s; callers
// share one fetch in flight.
function sqLoad() {
  if (Date.now() - SQ.at < 30000) return SQ.loading || Promise.resolve();
  SQ.at = Date.now();
  return SQ.loading = Promise.all([
    fetch("/api/stats").then(r => r.json()).catch(() => []),
    fetch("/api/sessions").then(r => r.json()).catch(() => ({})),
  ]).then(([st, se]) => { SQ.stats = st || []; SQ.games = (se && se.games) || []; });
}

function sqFind(q) {
  q = q.trim().toLowerCase();
  if (!q) return [];
  const digits = /^\d+$/.test(q);
  const match = (name, gc) => (name && name.toLowerCase().includes(q)) || (digits && gc && String(gc).includes(q));
  const hits = [], names = new Set();
  for (const p of (SNAP && SNAP.players) || []) if (match(p.name, p.guild_card)) {
    names.add(p.name);
    hits.push({group: "Online now", label: p.name, sub: `${p.class || ""} · ${p.room || p.stage}${p.guild_card ? " · GC " + p.guild_card : ""}`, go: () => openPlayer(p.session_id)});
  }
  for (const p of SQ.stats || []) if (match(p.name, p.guild_card)) {
    names.add(p.name);
    hits.push({group: "Characters", label: p.name, sub: `${p.class} · level ${p.level} · GC ${p.guild_card}`, go: () => openStats(p.guild_card)});
  }
  let games = 0;
  for (const g of SQ.games || []) {
    if (games >= 5) break; // newest first; the rest are a click away in Recorded games
    const who = (g.players || []).filter(n => n.toLowerCase().includes(q) || names.has(n));
    if (!who.length) continue;
    games++;
    hits.push({group: "Recorded games", label: g.name || g.file, sub: `${who.join(", ")} · ${new Date(g.created).toLocaleString()}`, go: () => { showTab("history"); openHistory(g.file); }});
    who.forEach(n => names.add(n));
  }
  for (const n of names) hits.push({group: "Drops", label: `Drops by ${n}`, sub: "dropped or picked up", go: () => dropsBy(n)});
  return hits.slice(0, 40);
}

function sqRender() {
  const box = $("sq-res"), q = $("sq").value;
  if (!q.trim()) { box.hidden = true; return; }
  SQ.hits = sqFind(q);
  SQ.sel = Math.min(SQ.sel, Math.max(0, SQ.hits.length - 1));
  let last = "";
  box.innerHTML = SQ.hits.length ? SQ.hits.map((h, i) => {
    const head = h.group !== last ? `<div class="sq-g">${h.group}</div>` : "";
    last = h.group;
    return `${head}<div class="sq-hit${i === SQ.sel ? " on" : ""}" data-i="${i}"><b>${esc(h.label)}</b><span>${esc(h.sub)}</span></div>`;
  }).join("") : `<div class="empty">No player, guild card or recorded game matches “${esc(q)}”.</div>`;
  box.hidden = false;
}

function sqGo(i) {
  const h = SQ.hits[i];
  if (!h) return;
  $("sq").value = ""; $("sq").blur(); $("sq-res").hidden = true;
  h.go();
}

(() => {
  const inp = $("sq"), box = $("sq-res");
  inp.addEventListener("focus", () => sqLoad().then(sqRender));
  inp.addEventListener("input", () => { SQ.sel = 0; sqRender(); sqLoad().then(sqRender); });
  inp.addEventListener("keydown", e => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      SQ.sel = (SQ.sel + (e.key === "ArrowDown" ? 1 : -1) + SQ.hits.length) % Math.max(1, SQ.hits.length);
      sqRender();
    } else if (e.key === "Enter") sqGo(SQ.sel);
    else if (e.key === "Escape") { inp.value = ""; box.hidden = true; inp.blur(); }
  });
  box.addEventListener("mousedown", e => { const h = e.target.closest("[data-i]"); if (h) { e.preventDefault(); sqGo(+h.dataset.i); } });
  inp.addEventListener("blur", () => setTimeout(() => { box.hidden = true; }, 100));
  document.addEventListener("keydown", e => {
    if (e.key === "/" && !/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName)) { e.preventDefault(); inp.focus(); }
  });
})();
