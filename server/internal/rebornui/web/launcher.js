// Copyright (C) 2026 the Dawngate Reborn contributors. SPDX-License-Identifier: AGPL-3.0-only
"use strict";
const $ = id => document.getElementById(id);
const token = (location.hash.match(/t=([0-9a-f]+)/) || [])[1] || "";
history.replaceState(null, "", "/");
const host = m => window.chrome && chrome.webview && chrome.webview.postMessage(m);
let st = null, tab = "", note = null, create = false, shown = false, ask = null;

function fit() { $("app").style.transform = `scale(${Math.min(innerWidth / 1280, innerHeight / 720)})`; }
addEventListener("resize", fit); fit();

async function call(name, body) {
  const r = await fetch("/api/" + name, { method: "POST", headers: { "Content-Type": "application/json", "X-Reborn-Launcher": token }, body: JSON.stringify(body || {}) });
  return r.ok ? r.json() : { error: "The launcher could not do that." };
}
async function act(name, body) { const r = await call(name, body); if (r.error) say(r.error); return r; }
function say(t) { $("p-text").textContent = t; $("p-text").classList.add("bad"); }

function el(tag, cls, text) { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; }
function day(s) { const d = new Date(s); return isNaN(d) ? "" : d.toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric" }); }
const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;
const cleanVer = v => String(v || "").replace(/^v/i, "");

// ---- drawing ----
const busy = p => ["checking", "working", "starting", "ingame"].includes(p);
function draw() {
  const s = st, live = s.live;
  $("app").dataset.phase = s.phase;
  const label = { checking: "Please wait", working: "Please wait", starting: "Starting", ingame: "PLAYING", install: "INSTALL", missing: "TRY AGAIN", ready: "PLAY" }[s.phase];
  $("play").firstElementChild.textContent = label;
  $("play").disabled = busy(s.phase);

  let text = s.text, detail = s.detail;
  if (s.phase === "ready") text = s.version ? `Patch ${cleanVer(s.version)} is ready` : "Ready to play";
  if (s.phase === "install") { text = "The game isn't on this PC yet"; detail = "1.3 GB download, about 3 GB on disk"; }
  if (s.phase === "missing") text = "Dawngate Reborn.exe isn't in this folder. Put the launcher next to it.";
  $("p-text").textContent = s.error || text;
  $("p-text").classList.toggle("bad", !!s.error || s.phase === "missing");
  $("p-detail").textContent = s.error ? "" : detail;
  const work = ["checking", "working", "starting"].includes(s.phase);
  $("bar").classList.toggle("run", work && s.pct < 0);
  $("bar").hidden = !work; $("play").hidden = work;
  $("pct").textContent = s.pct >= 0 ? s.pct + "%" : text; $("pct").classList.toggle("word", s.pct < 0); $("p-text").hidden = work && s.pct < 0;
  $("bar").querySelector("i").style.width = s.pct >= 0 && work ? s.pct + "%" : "";

  const sv = $("server"); sv.className = s.server; sv.hidden = work || s.phase === "install" || s.phase === "missing" || !!s.error && s.server === "offline"; sv.textContent = { online: "Server online", offline: "Server not answering", unknown: "Checking the server" }[s.server];
  // what goes on right now, without zeros: a quiet evening isn't a closed game
  const some = live ? [[live.players_online, "player online", "players online"], [live.matches_running, "match running", "matches running"], [live.pvp_queue, "in queue", "in queue"]].filter(x => x[0]) : [];
  const first = some.length && live.players_online ? some.shift() : null;
  $("count").hidden = !first;
  if (first) { $("c-n").textContent = first[0]; $("c-a").textContent = first[0] === 1 ? first[1] : first[2]; $("c-b").textContent = some.map(([n, one, many]) => n + " " + (n === 1 ? one : many)).join(", "); }

  const news = s.patches || [];
  $("latest").hidden = !news.length;
  if (news.length) { $("l-date").textContent = day(news[0].date); $("l-title").textContent = news[0].title; $("l-sum").textContent = news[0].summary; }
  if (s.community && /^https:\/\/discord\.gg\//.test(s.community.invite || "") && !/uwxGg4FZDA/i.test(s.community.invite)) $("discord").dataset.open = s.community.invite;

  const friends = s.friends, on = (friends || []).filter(f => f.state !== "offline");
  const have = { friends: !!friends || s.secure && !s.account, live: !!live, news: !!news.length };
  for (const k in have) $("t-" + k).hidden = !have[k];
  $("side").hidden = !have.friends && !have.live && !have.news;
  $("app").classList.toggle("panel", !$("side").hidden);
  place();
  $("me-i").hidden = !s.account; face($("me-i"), s.account, s); $("me-n").textContent = s.account || "New here?";
  $("me-s").textContent = s.phase === "ingame" ? "In game" : s.account ? "Account" : s.secure ? "Create an account or sign in" : "Create an account";
  const t = have[tab] ? tab : have.friends && friends && on.length ? "friends" : have.live ? "live" : have.friends ? "friends" : "news";
  for (const k in have) $("t-" + k).setAttribute("aria-selected", k === t);
  $("sum").textContent = t === "friends" ? (friends ? `${on.length} of ${friends.length} online` : "") : t === "live" ? `${plural((live.open_lobbies || []).length, "open lobby", "open lobbies")}, ${plural(live.matches_running, "match", "matches")} running` : "From our Discord";
  const sig = JSON.stringify([t, { friends, live, news }[t]]);
  if (!$("side").hidden && $("list").dataset.sig !== sig) {
    const top = $("list").dataset.tab === t ? $("list").scrollTop : 0;
    $("list").dataset.sig = sig; $("list").dataset.tab = t;
    $("list").replaceChildren(...{ friends: () => friendRows(friends), live: () => liveRows(live), news: () => news.map(newsRow) }[t]());
    $("list").scrollTop = top;
  }

  $("acct").hidden = !$("side").hidden || ["missing", "install"].includes(s.phase) || !s.account && !s.secure && s.phase !== "ready";
  $("a-name").textContent = s.account || "New here?";
  $("a-sub").textContent = s.account ? "Account" : s.secure ? "Sign in / Create account" : "Create an account";
  $("m-repair").disabled = s.phase !== "ready";
  $("m-ver").textContent = `Launcher ${cleanVer(s.launcher)}${s.version ? ", game " + cleanVer(s.version) : ""}`;
}
function row(tag, name, sub, right) { const r = el(tag, "item"); r.append(el("b", "", name), el("em", "", right), el("span", "", sub)); return r; }
// face shows the player's portrait from the game, or the first letter of the name when there is none.
function face(i, name, p) {
  const avatar = p.avatar ? p.avatar + (p.avatarItem ? "?item=" + encodeURIComponent(p.avatarItem) : "") : "";
  const key = avatar + (name || "?"); if (i.dataset.key === key) return i;
  i.dataset.key = key; i.textContent = (name || "").slice(0, 1).toUpperCase();
  if (avatar) { const im = new Image(); im.alt = ""; im.onload = () => i.dataset.key === key && i.replaceChildren(im); im.src = "/avatar/" + avatar; }
  return i;
}
function friendRows(list) {
  if (!list) { const b = el("button", "btn", "Sign in"), p = el("div", "none", "Sign in to see which friends are on."); b.onclick = () => sign(false); p.append(el("br"), b); return [p]; }
  if (!list.length) return [el("p", "none", "Friends you add in the game show up here.")];
  return list.map(f => {
    const r = el("div", "fr " + f.state), t = el("span"), min = Math.floor(f.secs / 60);
    t.append(el("b", "", f.name), el("em", "", { online: "Online", offline: "Offline", lobby: (f.kind || "Custom game") + ", in lobby", playing: [f.kind || "In a match", min && min + " min", f.shaper].filter(Boolean).join(", ") }[f.state] || "Online"));
    r.append(face(el("i"), f.name, f), t); return r;
  });
}
function newsRow(p, i) { const r = row("button", p.title, day(p.date), ""); if (p.summary) r.append(el("p", "", p.summary)); r.onclick = () => openNote(i); return r; }
function liveRows(l) {
  const out = [], where = x => [x.kind, x.region].filter(Boolean).join(", ");
  const lob = l.open_lobbies || [], run = l.running_games || [];
  if (lob.length) out.push(el("p", "sub", "Open lobbies"), ...lob.map(x => row("div", x.name || "Custom game", where(x) + (x.private ? ", private" : "") + (x.bots_enabled ? ", bots" : ""), plural(x.players, "player", "players"))));
  if (run.length) out.push(el("p", "sub", "Matches running"), ...run.map(x => row("div", x.name || x.kind || "Match", (x.name ? where(x) + ", " : x.region ? x.region + ", " : "") + plural(x.players, "player", "players"), Math.floor(x.elapsed_sec / 60) + " min")));
  if (!out.length) out.push(el("p", "none", "No open lobbies or matches right now. Start one, or find a group on Discord."));
  return out;
}

// ---- the scene: one Shaper for each start ----
// at: the picture's left, top and height on the 1280 x 720 canvas; by: the same beside the panel.
// c: the Shaper's light, solid and dark colours (the kit's guide sheets); hue: how strongly they tint the sky.
const heroes = [
  { f: "voluc", at: [580, 40, 790], by: [446, 50, 740], c: ["#f8ffc1", "#7eff47", "#2c8a09"], hue: .5 },
  { f: "tess", at: [500, 52, 720], by: [464, 66, 620], c: ["#ffe7a8", "#e9ad51", "#a3622a"], hue: .6 },
  { f: "kensu", at: [448, 58, 660], by: [476, 72, 610], c: ["#ffb143", "#f75819", "#b0200a"], hue: .6 },
  { f: "mina", at: [520, 48, 680], by: [292, 58, 625], c: ["#b8fff8", "#19d2df", "#1f7fa8"], hue: .62 },
  { f: "salous", at: [620, 50, 760], by: [492, 54, 710], c: ["#b8f07a", "#3fa84e", "#1f5a3a"], hue: .6 },
  { f: "king-of-masks", at: [510, 60, 730], by: [412, 58, 690], c: ["#b6a8ff", "#5a44d0", "#241855"], hue: .62 },
];
const rgb = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16));
const mix = (a, b, t) => "#" + rgb(a).map((v, i) => Math.round(v + (rgb(b)[i] - v) * t).toString(16).padStart(2, "0")).join("");
const lum = h => { const [r, g, b] = rgb(h).map(v => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4); return .2126 * r + .7152 * g + .0722 * b; };
function paint([light, solid, dark], hue) {
  const v = { light, solid, dark, hue, p1: mix(solid, dark, .15), p2: mix(solid, dark, .5), p3: mix(dark, "#120c12", .2), glow: solid + "52" };
  while (lum(v.p2) > .24) { v.p1 = mix(v.p1, "#0c120c", .08); v.p2 = mix(v.p2, "#0c120c", .08); } // the pale letters stay readable
  v.ember = solid; for (let t = 0; lum(v.ember) < .3 && t < 1; t += .1) v.ember = mix(solid, light, t); // small text on dark
  if (lum(v.ember) > .6) v.ember = mix(solid, light, .35);
  for (const k in v) $("app").style.setProperty("--" + k, v[k]);
}
let hero = heroes[0];
function place() {
  const [x, y, h] = $("app").classList.contains("panel") ? hero.by : hero.at, im = $("hero");
  im.style.left = x + "px"; im.style.top = y + "px"; im.style.height = h + "px";
  $("app").style.setProperty("--gx", (x === hero.at[0] ? 940 : 760) + "px");
}
(function pick() {
  let i = Math.floor(Math.random() * heroes.length);
  try { i = (Number(localStorage.getItem("hero") ?? i - 1) + 1) % heroes.length || 0; localStorage.setItem("hero", i); } catch (e) { /* no storage: any of them */ }
  hero = heroes[i];
  paint(hero.c, hero.hue);
  $("h-name").textContent = hero.f.split("-").map(w => w === "of" ? w : w[0].toUpperCase() + w.slice(1)).join(" ");
  $("hero").src = "shapers/" + hero.f + ".webp";
})();
function enter() { $("hero").decode().catch(() => {}).then(() => requestAnimationFrame(() => $("hero").classList.add("in"))); }
// The scene follows the mouse a little. Nothing moves, and nothing is drawn, while the mouse rests.
if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
  let mx = 0, my = 0, px = 0, py = 0, run = false;
  const step = () => {
    px += (mx - px) * .09; py += (my - py) * .09;
    run = Math.abs(mx - px) + Math.abs(my - py) > .002;
    $("art").style.transform = `translate(${(-px * 12).toFixed(2)}px,${(-py * 7).toFixed(2)}px)`;
    $("cast").style.transform = `translate(${(px * 14).toFixed(2)}px,${(py * 7).toFixed(2)}px)`;
    if (run) requestAnimationFrame(step);
  };
  addEventListener("mousemove", e => { mx = e.clientX / innerWidth - .5; my = e.clientY / innerHeight - .5; if (!run) { run = true; requestAnimationFrame(step); } });
}

// ---- patch notes: a small part of Markdown, as text nodes only ----
function inline(to, s) {
  const re = /\*\*(.+?)\*\*|__(.+?)__|\*(.+?)\*|_(.+?)_|\[([^\]]+)\]\((https:\/\/[^\s)]+)\)/g; let at = 0, m;
  while ((m = re.exec(s))) {
    to.append(s.slice(at, m.index)); at = re.lastIndex;
    if (m[5]) { const a = el("a", "", m[5]), u = m[6]; a.onclick = () => act("open", { url: u }); to.append(a); }
    else to.append(el(m[1] || m[2] ? "b" : "i", "", m[1] || m[2] || m[3] || m[4]));
  }
  to.append(s.slice(at));
}
function markdown(src) {
  const out = []; let ul = null, p = null;
  for (const raw of String(src || "").split("\n")) {
    const l = raw.trim(); let m;
    if (!l) { ul = p = null; continue; }
    if ((m = l.match(/^#{1,6}\s+(.*)/))) { const h = el("h3"); inline(h, m[1]); out.push(h); ul = p = null; }
    else if ((m = l.match(/^[-*•]\s+(.*)/))) { if (!ul) out.push(ul = el("ul")); const li = el("li"); inline(li, m[1]); ul.append(li); p = null; }
    else { if (!p) out.push(p = el("p")); else p.append(el("br")); inline(p, l); ul = null; }
  }
  return out;
}
function openNote(i) {
  const p = note = st.patches[i];
  $("n-date").textContent = day(p.date); $("n-title").textContent = p.title;
  const b = markdown(p.body || p.summary);
  if (p.image) { const im = el("img"); im.alt = ""; im.src = "/img/" + i; im.onerror = () => im.remove(); b.unshift(im); }
  $("n-text").replaceChildren(...b); $("n-text").parentNode.scrollTop = 0;
  $("n-web").hidden = !/^https:\/\//.test(p.url || "");
  dialog("d-note");
}

// ---- dialogs ----
function dialog(id) { for (const d of $("veil").children) d.hidden = d.id !== id; $("veil").hidden = !id; if (id) { const f = $(id).querySelector("input,.hot,[data-x]"); f && f.focus(); } }
function question(title, text, go, then) { $("q-title").textContent = title; $("q-text").textContent = text; $("q-go").textContent = go; ask = then; dialog("d-ask"); }
$("q-go").onclick = () => { dialog(); ask && ask(); };
$("veil").onclick = e => { if (e.target === $("veil") && $("d-sign").hidden && $("d-acct").hidden || e.target.closest("[data-x]")) dialog(); };
addEventListener("keydown", e => { if (e.key === "Escape") { dialog(); $("menu").hidden = true; } });
function sign(c) {
  create = c; $("s-title").textContent = c ? "Create your account" : "Sign in";
  $("s-lead").textContent = c ? "Use the same name and password on the game's login screen." : "The account you use on the game's login screen.";
  $("s-pw2l").hidden = !c; $("s-go").textContent = c ? "Create account" : "Sign in"; $("s-swap").textContent = c ? "I have an account" : "Create an account";
  $("s-err").hidden = true; dialog("d-sign");
}
$("s-swap").onclick = () => sign(!create);
const validName = n => n.length >= 3 && n.length <= 32 && /^[A-Za-z0-9._@-]+$/.test(n);
$("d-sign").onsubmit = async e => {
  e.preventDefault();
  const bad = t => { $("s-err").textContent = t; $("s-err").hidden = false; };
  const name = $("s-name").value.trim(), pw = $("s-pw").value;
  if (!name) return bad("Type a username.");
  if (create && !validName(name)) return bad("Username must be 3 to 32 characters using letters, digits, and . _ - @ only.");
  if (!pw) return bad("Type your password.");
  if (create && pw.length < 8) return bad("The password needs 8 or more characters.");
  if (create && pw !== $("s-pw2").value) return bad("The passwords are not the same.");
  $("s-go").disabled = true;
  const r = await call("signin", { name, password: pw, create });
  $("s-go").disabled = false;
  if (r.error) return bad(r.error);
  $("s-pw").value = $("s-pw2").value = ""; dialog();
};
function acctTab(which) {
  const isName = which === "name";
  $("at-name").setAttribute("aria-selected", String(isName));
  $("at-pw").setAttribute("aria-selected", String(!isName));
  $("ac-f-name").hidden = !isName;
  $("ac-f-pw").hidden = isName;
  $("ac-err").hidden = $("ac-ok").hidden = $("ac-pw-err").hidden = $("ac-pw-ok").hidden = true;
  (isName ? $("ac-name") : $("ac-pw")).focus();
}
function openAccount() {
  $("ac-who").textContent = `Signed in as ${st.account}. Use this username and password on the game's login screen.`;
  $("ac-name").value = "";
  $("ac-pw").value = $("ac-pw2").value = "";
  acctTab("name");
  dialog("d-acct");
}
$("at-name").onclick = () => acctTab("name");
$("at-pw").onclick = () => acctTab("pw");
$("ac-out").onclick = $("ac-out2").onclick = () => question("Sign out?", `${st.account} will be signed out on this PC.`, "Sign out", () => act("signout"));
$("ac-f-name").onsubmit = async e => {
  e.preventDefault();
  $("ac-err").hidden = $("ac-ok").hidden = true;
  const n = $("ac-name").value.trim();
  if (!validName(n)) { $("ac-err").textContent = "Username must be 3 to 32 characters using letters, digits, and . _ - @ only."; $("ac-err").hidden = false; return; }
  $("ac-save-name").disabled = true;
  const r = await call("rename", { name: n });
  $("ac-save-name").disabled = false;
  if (r.error) { $("ac-err").textContent = r.error; $("ac-err").hidden = false; return; }
  $("ac-name").value = "";
  $("ac-who").textContent = `Signed in as ${r.name || n}. Use this username and password on the game's login screen.`;
  $("ac-ok").textContent = `Username updated to ${r.name || n}.`;
  $("ac-ok").hidden = false;
};
$("ac-f-pw").onsubmit = async e => {
  e.preventDefault();
  $("ac-pw-err").hidden = $("ac-pw-ok").hidden = true;
  const pw = $("ac-pw").value, pw2 = $("ac-pw2").value;
  if (pw.length < 8) { $("ac-pw-err").textContent = "The password needs 8 or more characters."; $("ac-pw-err").hidden = false; return; }
  if (pw !== pw2) { $("ac-pw-err").textContent = "The passwords are not the same."; $("ac-pw-err").hidden = false; return; }
  $("ac-save-pw").disabled = true;
  const r = await call("password", { password: pw });
  $("ac-save-pw").disabled = false;
  if (r.error) { $("ac-pw-err").textContent = r.error; $("ac-pw-err").hidden = false; return; }
  $("ac-pw").value = $("ac-pw2").value = "";
  $("ac-pw-ok").textContent = "Password updated.";
  $("ac-pw-ok").hidden = false;
};
$("me").onclick = $("acct").onclick = () => {
  if (st.account) return st.secure ? openAccount() : question("Sign out?", `${st.account} will be signed out on this PC.`, "Sign out", () => act("signout"));
  if (st.secure) return sign(true);
  question("Create an account", "This opens the setup window, where you choose a name and password. The password stays hidden: nothing appears while you type it. It then starts the game, so use the same name and password on the login screen.", "Open setup", () => act("classic"));
};

// ---- buttons ----
$("play").onclick = () => act({ install: "install", missing: "retry" }[st.phase] || "play");
$("l-read").onclick = () => openNote(0);
$("n-web").onclick = () => act("open", { url: note.url });
for (const k of ["friends", "live", "news"]) $("t-" + k).onclick = () => { tab = k; draw(); };
for (const b of document.querySelectorAll("[data-open]")) b.onclick = () => act("open", { url: b.dataset.open });
$("gear").onclick = e => { $("menu").hidden = !$("menu").hidden; e.stopPropagation(); };
addEventListener("click", () => { $("menu").hidden = true; });
$("m-repair").onclick = () => act("repair");
$("m-folder").onclick = () => act("folder", { what: "game" });
$("m-logs").onclick = () => act("folder", { what: "logs" });
$("min").onclick = () => host("min");
$("close").onclick = () => {
  if (st && st.phase === "working") return question("Close the launcher?", "The work stops now. A download goes on where it stopped the next time you open the launcher.", "Close", () => host("close"));
  host("close");
};
$("strip").onmousedown = e => { if (e.button === 0 && !e.target.closest("button")) host("drag"); };
addEventListener("contextmenu", e => { if (!e.target.closest("input,.text")) e.preventDefault(); });

(async function poll() {
  let mark = "";
  for (;;) {
    try {
      const r = await fetch("/api/state?after=" + mark, { headers: { "X-Reborn-Launcher": token } });
      if (!r.ok) throw 0;
      mark = r.headers.get("X-State"); st = await r.json(); draw();
      if (!shown) { shown = true; enter(); await document.fonts.ready; requestAnimationFrame(() => requestAnimationFrame(() => host("shown"))); }
    } catch (e) { await new Promise(f => setTimeout(f, 1000)); }
  }
})();
