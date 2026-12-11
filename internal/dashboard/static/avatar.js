"use strict";
// Character portraits drawn from the appearance data a client sends in its
// character block (61/98): class (race, sex and role), hair style and RGB
// colour, skin, costume, face and the height/build proportions. These are
// sketches, not the game's models: the models live on the disc, and BoGoma
// draws only what the protocol tells it.
//
//   avatarSVG(view, "face", 64)   head and shoulders
//   avatarSVG(view, "body", 160)  full figure, scaled by the proportions
//
// view is a player card from the snapshot or /api/players: class, section_id,
// name and look {costume, skin, face, head, hair, hair_rgb, proportion_x/y}.
//
// When the server has the character models from your own disc (extract
// writes them to data/models; /api/meta says avatars: true), avatarHTML and
// avatarImage show the real model rendered by /api/avatar/{session} instead,
// falling back to the sketch if a render fails.

const AV = {views: new Map(), failed: new Set()};

function avatarURL(v, kind, size) {
  if (!META.avatars || !v.class || v.session_id == null || AV.failed.has(v.session_id)) return "";
  // The look is in the URL so a changed appearance is a new image.
  const k = encodeURIComponent(JSON.stringify([v.class, v.section_id, v.look || null]));
  return `/api/avatar/${v.session_id}?kind=${kind}&size=${size}&k=${k}`;
}

// avatarHTML: an <img> of the disc model, or the sketch as inline SVG.
function avatarHTML(v, kind = "face", size = 64) {
  const url = avatarURL(v, kind, size * 2); // 2x for sharp edges
  if (!url) return avatarSVG(v, kind, size);
  AV.views.set(v.session_id, v);
  const w = kind === "face" ? size : size / 2;
  return `<img class="av-img" src="${url}" width="${w}" height="${size}" alt="" data-session="${v.session_id}" data-kind="${kind}" data-size="${size}" onerror="avFail(this)">`;
}

// avatarImage: for inside an SVG, an <image> sized w x h at 0,0.
function avatarImage(v, size) {
  const url = avatarURL(v, "face", size * 3);
  if (!url) return "";
  return `<image href="${url}" width="${size}" height="${size}" data-session="${v.session_id}" onerror="avFail(this)"/>`;
}

function avFail(img) {
  const s = +img.dataset.session;
  AV.failed.add(s);
  const v = AV.views.get(s);
  if (img.tagName.toLowerCase() === "img" && v) img.outerHTML = avatarSVG(v, img.dataset.kind, +img.dataset.size);
  else img.remove();
}

const AV_CLASSES = {
  HUmar: {race: "human", sex: "m", role: "HU"}, HUnewearl: {race: "newman", sex: "f", role: "HU"},
  HUcast: {race: "android", sex: "m", role: "HU"}, RAmar: {race: "human", sex: "m", role: "RA"},
  RAcast: {race: "android", sex: "m", role: "RA"}, RAcaseal: {race: "android", sex: "f", role: "RA"},
  FOmarl: {race: "human", sex: "f", role: "FO"}, FOnewm: {race: "newman", sex: "m", role: "FO"},
  FOnewearl: {race: "newman", sex: "f", role: "FO"},
};
const AV_SKIN = ["#f3d2b3", "#dcaa80", "#8f5c3c"];
const AV_ANDROID = ["#9aa6b4", "#c7b06a", "#5e6b7b", "#b65c5c", "#6c8f6a", "#8b7bb5"];
const AV_COSTUME = ["#c0392b", "#2e86de", "#27ae60", "#8e44ad", "#e67e22", "#16a085", "#d4ac0d", "#7f8c8d", "#d35400"];

function avShade(hex, f) {
  const n = parseInt(hex.slice(1), 16), c = [n >> 16, (n >> 8) & 255, n & 255].map(v => Math.max(0, Math.min(255, Math.round(v * f))));
  return "#" + c.map(v => v.toString(16).padStart(2, "0")).join("");
}

function avatarSVG(v, mode = "face", size = 64) {
  const look = v.look || {costume: 0, skin: 0, face: 0, head: 0, hair: 0, hair_rgb: [120, 90, 60], proportion_x: 0.5, proportion_y: 0.5};
  const cls = AV_CLASSES[v.class] || {race: "human", sex: "m", role: "HU"};
  const android = cls.race === "android", fem = cls.sex === "f";
  const skin = android ? AV_ANDROID[look.skin % AV_ANDROID.length] : AV_SKIN[look.skin % AV_SKIN.length];
  const suit = AV_COSTUME[look.costume % AV_COSTUME.length];
  const accent = (typeof SEC !== "undefined" && SEC[v.section_id]) || "#ffa657";
  const rgb = look.hair_rgb || [120, 90, 60];
  const hair = `rgb(${rgb.map(c => Math.max(0, Math.min(255, c))).join(",")})`;
  const style = look.hair % 3, eyes = look.face % 3;

  // Head, centred at (50, hy), radius 15.
  const head = hy => {
    let s = "";
    if (cls.race === "newman") // long pointed ears behind the head
      s += `<path d="M37 ${hy - 2}L25 ${hy - 12}L38 ${hy + 4}Z M63 ${hy - 2}L75 ${hy - 12}L62 ${hy + 4}Z" fill="${avShade(skin, 0.92)}"/>`;
    if (!android && fem) // long hair behind the head
      s += `<path d="M33 ${hy - 4}Q30 ${hy + 22} ${style === 2 ? 34 : 38} ${hy + (style === 1 ? 30 : 22)}L62 ${hy + (style === 1 ? 30 : 22)}Q70 ${hy + 22} 67 ${hy - 4}Z" fill="${hair}" opacity="0.92"/>`;
    s += android
      ? `<rect x="35" y="${hy - 16}" width="30" height="31" rx="${fem ? 13 : 8}" fill="${skin}" stroke="${avShade(skin, 0.6)}" stroke-width="1.2"/>
         <rect x="38" y="${hy - 5}" width="24" height="7" rx="3.5" fill="${accent}" opacity="0.9"/>
         ${fem ? "" : `<rect x="47" y="${hy - 22}" width="6" height="8" rx="2" fill="${avShade(skin, 0.75)}"/>`}`
      : `<circle cx="50" cy="${hy}" r="15" fill="${skin}"/>`;
    if (!android) {
      const ey = hy + 1, w = eyes === 0 ? 2.2 : eyes === 1 ? 2.8 : 1.8;
      s += `<ellipse cx="44" cy="${ey}" rx="${w}" ry="2.6" fill="#1b1f24"/><ellipse cx="56" cy="${ey}" rx="${w}" ry="2.6" fill="#1b1f24"/>`;
      s += `<path d="M46 ${hy + 8}Q50 ${hy + 10} 54 ${hy + 8}" stroke="${avShade(skin, 0.6)}" stroke-width="1.2" fill="none"/>`;
      // Fringe: three styles.
      const top = [`M35 ${hy - 3}Q38 ${hy - 20} 50 ${hy - 18}Q62 ${hy - 20} 65 ${hy - 3}Q58 ${hy - 11} 50 ${hy - 9}Q42 ${hy - 11} 35 ${hy - 3}Z`,
        `M34 ${hy}Q34 ${hy - 20} 50 ${hy - 19}Q66 ${hy - 20} 66 ${hy}L60 ${hy - 8}L54 ${hy - 4}L50 ${hy - 9}L44 ${hy - 4}L40 ${hy - 8}Z`,
        `M35 ${hy - 2}Q36 ${hy - 22} 52 ${hy - 19}Q67 ${hy - 16} 65 ${hy - 2}Q56 ${hy - 14} 35 ${hy - 2}Z`][style];
      s += `<path d="${top}" fill="${hair}"/>`;
      if (cls.role === "RA") s += `<rect x="36" y="${hy - 4}" width="28" height="4" rx="2" fill="${suit}" opacity="0.85"/>`; // headband/visor
      if (cls.role === "FO" && fem) // force hat
        s += `<path d="M30 ${hy - 10}Q50 ${hy - 18} 70 ${hy - 10}L58 ${hy - 14}L50 ${hy - 36}L42 ${hy - 14}Z" fill="${suit}" stroke="${avShade(suit, 0.6)}" stroke-width="1"/>`;
    }
    return s;
  };

  if (mode === "face") {
    const hy = 40;
    const shoulders = `<path d="M18 100Q20 66 50 64Q80 66 82 100Z" fill="${suit}"/>
      ${cls.role === "HU" ? `<path d="M18 80Q22 66 36 66L34 78Z M82 80Q78 66 64 66L66 78Z" fill="${avShade(suit, 0.7)}"/>` : ""}
      <path d="M42 64L50 74L58 64" fill="none" stroke="${accent}" stroke-width="2.5"/>`;
    return `<svg class="av" viewBox="0 0 100 100" width="${size}" height="${size}" role="img" aria-label="portrait of ${esc(v.name || "")}">
      <rect width="100" height="100" rx="14" fill="#151b24"/>${shoulders}${head(hy)}</svg>`;
  }

  // Full body: proportions scale the figure (y height, x build).
  const sy = 0.88 + 0.22 * (look.proportion_y ?? 0.5), sx = 0.85 + 0.3 * (look.proportion_x ?? 0.5);
  const robe = cls.role === "FO";
  const body = `
    <g transform="translate(50 196) scale(${sx.toFixed(3)} ${sy.toFixed(3)}) translate(-50 -196)">
      <rect x="39" y="128" width="9" height="62" rx="4" fill="${avShade(suit, 0.55)}"/>
      <rect x="52" y="128" width="9" height="62" rx="4" fill="${avShade(suit, 0.55)}"/>
      <rect x="37" y="184" width="12" height="9" rx="3" fill="#2b2f36"/><rect x="51" y="184" width="12" height="9" rx="3" fill="#2b2f36"/>
      ${robe ? `<path d="M36 70Q50 64 64 70L72 160Q50 168 28 160Z" fill="${suit}"/>`
             : `<path d="M35 70Q50 64 65 70L63 132Q50 138 37 132Z" fill="${suit}"/>`}
      <rect x="37" y="112" width="26" height="5" fill="${accent}" opacity="0.9"/>
      <path d="M35 72Q27 76 26 100L24 124L30 125L33 102L37 82Z" fill="${avShade(suit, 0.8)}"/>
      <path d="M65 72Q73 76 74 100L76 124L70 125L67 102L63 82Z" fill="${avShade(suit, 0.8)}"/>
      <circle cx="27" cy="127" r="4" fill="${skin}"/><circle cx="73" cy="127" r="4" fill="${skin}"/>
      ${cls.role === "HU" ? `<path d="M30 74Q34 64 44 66L40 78Z M70 74Q66 64 56 66L60 78Z" fill="${avShade(suit, 0.65)}"/>` : ""}
      ${android ? "" : `<rect x="46" y="60" width="8" height="8" fill="${skin}"/>`}
      ${head(46)}
    </g>`;
  return `<svg class="av" viewBox="0 0 100 200" width="${size / 2}" height="${size}" role="img" aria-label="full figure of ${esc(v.name || "")}">
    <ellipse cx="50" cy="194" rx="26" ry="4" fill="#000" opacity="0.35"/>${body}</svg>`;
}
