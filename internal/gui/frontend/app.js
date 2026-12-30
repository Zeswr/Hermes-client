import { Call, Events, Clipboard } from "/wails/runtime.js";
import { t, setLang, applyStatic } from "./i18n.js";

const api = (method, ...args) => Call.ByName("hermes/internal/gui.API." + method, ...args);
const $ = (id) => document.getElementById(id);

let status = null;
let busy = false;
let connsTimer = null;

// ---------- helpers ----------

const capitalize = (s) => (s ? s.charAt(0).toUpperCase() + s.slice(1) : s);

function toast(text, bad = false, ms = bad ? 7000 : 2500) {
  if (!bad && Date.now() < noticeUntil) return; // "Subscription refreshed" would hide it
  const el = $("toast");
  el.textContent = capitalize(text);
  el.classList.toggle("bad", bad);
  el.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => (el.hidden = true), ms);
}

// What the backend wants said once (a subscription moved); nothing while
// the window is hidden, so it is asked again when it gets the focus.
let noticeUntil = 0;
async function showNotice() {
  if (!status?.notice) return;
  const text = await api("TakeNotice");
  if (!text) return;
  noticeUntil = 0;
  toast(text, false, 7000);
  noticeUntil = Date.now() + 7000;
}
window.addEventListener("focus", () => showNotice());

const errText = (e) => (e && (e.message || e.toString())) || t("unknownError");

// Runs an action; errors go to a toast (core errors also show in the banner).
async function act(fn, okKey) {
  try {
    const r = await fn();
    if (okKey) toast(t(okKey));
    return r ?? true; // Go methods returning only an error resolve to null
  } catch (e) {
    toast(errText(e), true);
    return undefined;
  }
}

// bytes → [number, unit]
function size(n) {
  const u = ["units.B", "units.KB", "units.MB", "units.GB", "units.TB"];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return [i === 0 ? String(n) : n.toFixed(n < 10 ? 1 : 0), t(u[i])];
}
const bytes = (n) => size(n).join(" ");

// "Auto → Germany" when the core picks the server
function selectedName(st) {
  if (st.selected !== "auto") return st.selected;
  return st.auto_now ? `${t("auto.name")} → ${st.auto_now}` : t("auto.name");
}

// Traffic and expiry the provider reports (Subscription-Userinfo).
function subInfo(info) {
  if (!info) return null;
  const parts = [];
  let warn = false;
  const used = info.upload + info.download;
  // panels mark "unlimited" with 0 or a huge limit (1000 TB)
  if (info.total > 0 && info.total < 100 * 2 ** 40) {
    parts.push(`${bytes(used)} / ${bytes(info.total)}`);
    warn = used >= info.total * 0.9;
  } else if (used > 0) { // unlimited and nothing counted: only the date
    parts.push(`${bytes(used)} / ∞`);
  }
  if (info.expire > 0) {
    const days = Math.ceil((info.expire * 1000 - Date.now()) / 86400000);
    const date = new Date(info.expire * 1000).toLocaleDateString(document.documentElement.lang === "ru" ? "ru-RU" : "en-GB");
    if (days <= 0) {
      parts.push(`${t("info.expired")} ${date}`);
      warn = true;
    } else {
      parts.push(`${t("info.until")} ${date} (${days} ${t("info.days")})`);
      warn ||= days < 3;
    }
  }
  if (!parts.length) return null;
  return el("span", "sub-meta" + (warn ? " warn" : ""), parts.join(" · "));
}

function ago(iso) {
  const ts = Date.parse(iso);
  if (!ts || ts < 0) return "";
  const m = Math.round((Date.now() - ts) / 60000);
  if (m < 1) return t("ago.now");
  if (m < 60) return `${m} ${t("ago.min")}`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h} ${t("ago.h")}`;
  return `${Math.round(h / 24)} ${t("ago.d")}`;
}

const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
};

const splitList = (s, commas) =>
  s.split(commas ? /[\n,]/ : "\n").map((v) => v.trim()).filter(Boolean);

// ---------- status ----------

const STATE_DOT = { stopped: "", checking: "busy", starting: "busy", running: "on", stopping: "busy", failed: "bad" };

function render(st) {
  if (!status || status.language !== st.language) setLang(st.language);
  status = st;

  const running = ["running", "starting", "checking"].includes(st.state);
  $("state-label").textContent = t("state." + st.state);
  $("dot").className = "dot " + (STATE_DOT[st.state] || "");
  const conn = $("connect");
  const connected = running || st.reconnecting; // a pending reconnect is still "connected"
  conn.textContent = t(connected ? "btn.disconnect" : "btn.connect");
  conn.classList.toggle("stop", connected);
  conn.disabled = busy || st.state === "stopping";
  // the core the picked server goes through: Xray while it runs, else sing-box
  $("version").textContent = st.xray_version ? "Xray " + st.xray_version
    : st.core_version ? "sing-box " + st.core_version : "";
  $("dev").hidden = !st.dev_no_tun;
  const selSub = st.subs.find((x) => x.id === st.selected_sub);
  const server = selectedName(st);
  $("state-sub").textContent = !st.selected ? t("status.noServer")
    : st.subs.length > 1 && selSub ? `${server} · ${selSub.name}` : server;
  $("metrics").style.opacity = st.state === "running" ? 1 : 0.35;
  if (st.state !== "running") resetTraffic();

  // the tunnel is down while the user is connected: blocked and/or retrying
  $("ks-banner").hidden = !((st.kill_switch || st.reconnecting) && !running);
  $("ks-title").textContent = t(st.kill_switch ? "ks.title" : "ks.downTitle");
  $("ks-unblock").textContent = t(st.kill_switch ? "ks.unblock" : "btn.disconnect");
  retryUntil = st.reconnecting ? Date.now() + st.retry_in * 1000 : 0;
  showRetry();
  if (st.reconnecting && !running) $("state-label").textContent = t("state.reconnecting");

  const note = $("route-note");
  note.hidden = !(st.state === "running" && st.missing_lists.length);
  note.textContent = st.warning ? t("routing.partial") : t("routing.loading");

  const e = st.error;
  $("error").hidden = !e;
  if (e) {
    $("error-title").textContent = e.stage ? t("stage." + e.stage) : t("error.title");
    $("error-hint").textContent = capitalize(e.hint || "");
    $("error-path").textContent = e.path ? t("error.where") + e.path : "";
    $("error-msg").textContent = capitalize(e.message);
    $("error-raw").textContent = e.raw || "";
    $("error-raw-box").hidden = !e.raw;
  }
  $("warning").hidden = !st.warning;
  $("warning-text").textContent = st.warning || "";
  $("warning-detail").textContent = st.warning_detail || "";

  renderUpdate(st);
  renderQuickProfiles(st);
  renderNodes(st);
  renderSettings(st);
}

// ---------- updates ----------

let updateLater = ""; // the version "Later" hid the banner for (this run)

function renderUpdate(st) {
  const u = st.update || {};
  $("app-version").textContent = st.version || "";
  const progress = t("update.downloading", { p: u.progress || 0 });
  const show = !!u.downloading || (!!u.available && u.available !== updateLater);
  $("update-banner").hidden = !show;
  if (show) {
    $("update-title").textContent = t("update.available", { v: u.available });
    $("update-text").textContent = u.downloading ? progress : capitalize(u.error || t("update.text"));
    $("update-actions").hidden = !!u.downloading;
    $("update-notes").hidden = !u.page;
  }
  $("update-check").disabled = !!(u.checking || u.downloading);
  $("update-state").textContent = u.checking ? t("update.checking") : u.downloading ? progress
    : u.available ? t("update.available", { v: u.available })
    : u.error ? capitalize(u.error) : u.checked ? t("update.latest") : "";
}

$("update-check").onclick = () => act(() => api("CheckUpdate"));
$("update-install").onclick = () => act(() => api("InstallUpdate"));
$("update-notes").onclick = () => act(() => api("OpenReleasePage", status?.update?.page || ""));
$("update-later").onclick = () => {
  updateLater = status?.update?.available || "";
  $("update-banner").hidden = true;
};

// ---------- traffic ----------

function resetTraffic() {
  showSpeed(0, 0);
}

function showSpeed(up, down) {
  const [u, uu] = size(up);
  const [d, du] = size(down);
  $("up").textContent = u;
  $("up-unit").textContent = uu + t("units.perSec");
  $("down").textContent = d;
  $("down-unit").textContent = du + t("units.perSec");
}

Events.On("traffic", (ev) => showSpeed(ev.data.up, ev.data.down));

// ---------- quick profile switch ----------

// Up to three profiles fit as a segmented control; more become a list.
function renderQuickProfiles(st) {
  const box = $("quick-profiles");
  const pick = (id) => id !== status.active_profile && act(() => api("SetActiveProfile", id));
  if (st.profiles.length > 3) {
    const sel = el("select", "quick-select");
    for (const p of st.profiles) {
      const o = el("option", "", p.name);
      o.value = p.id;
      o.selected = p.id === st.active_profile;
      sel.append(o);
    }
    sel.onchange = () => pick(sel.value);
    box.className = "";
    box.replaceChildren(sel);
    return;
  }
  box.className = "segmented fit";
  box.replaceChildren(
    ...st.profiles.map((p) => {
      const b = el("button", p.id === st.active_profile ? "on" : "", p.name);
      b.type = "button";
      b.title = p.name;
      b.onclick = () => pick(p.id);
      return b;
    }),
  );
}

// ---------- servers ----------

// Subscriptions are collapsible blocks. The one holding the selected server
// is open, others closed, until the user opens or closes one by hand.
const openState = loadOpenState();

function loadOpenState() {
  try { return JSON.parse(localStorage.getItem("subs-open")) || {}; } catch { return {}; }
}
function saveOpenState() {
  try { localStorage.setItem("subs-open", JSON.stringify(openState)); } catch {}
}

// confirmClick: the first click arms the button, the second one within 3 s acts.
function confirmClick(btn, action) {
  if (btn.dataset.armed) {
    delete btn.dataset.armed;
    action();
    return;
  }
  btn.dataset.armed = "1";
  const label = btn.textContent;
  btn.textContent = t("subs.sure");
  setTimeout(() => {
    if (btn.dataset.armed) {
      delete btn.dataset.armed;
      btn.textContent = label;
    }
  }, 3000);
}

// A link a service sent: where it leads is shown before it opens. The site's
// name is as the browser takes it: look-alike letters show as xn--….
function askLink(link, open) {
  let host;
  try { host = new URL(link).hostname; } catch { return; }
  const d = $("link-dialog");
  $("link-host").textContent = host;
  $("link-url").textContent = link;
  $("link-cancel").onclick = () => d.close();
  $("link-copy").onclick = () => (d.close(), act(() => Clipboard.SetText(link), "toast.copied"));
  $("link-open").onclick = () => (d.close(), act(open));
  d.onclick = (ev) => ev.target === d && d.close(); // beside it
  d.showModal();
}

// A message of the subscription's service; hidden, it stays so until the
// service sends another one.
const hiddenMessages = (() => {
  try { return JSON.parse(localStorage.getItem("messages-hidden")) || {}; } catch { return {}; }
})();
function messageBox(id, text, links) {
  const box = el("div", "sub-message");
  const x = el("button", "icon", "×");
  x.title = t("subs.hideMessage");
  x.onclick = () => {
    hiddenMessages[id] = text;
    try { localStorage.setItem("messages-hidden", JSON.stringify(hiddenMessages)); } catch {}
    renderNodes(status);
  };
  const body = el("span", "");
  const link = (i, label) => {
    const a = el("a", "", label);
    a.href = "#";
    a.title = links[i];
    a.onclick = (ev) => (ev.preventDefault(), askLink(links[i], () => api("OpenMessageLink", id, i, links[i])));
    return a;
  };
  // the longest first: one link may begin another
  const order = links.map((l, i) => i).sort((a, b) => links[b].length - links[a].length);
  for (let rest = text; rest;) {
    let at = -1, which = -1;
    for (const i of order) {
      const p = rest.indexOf(links[i]);
      if (p >= 0 && (at < 0 || p < at)) [at, which] = [p, i];
    }
    if (at < 0) {
      body.append(rest);
      break;
    }
    body.append(rest.slice(0, at), link(which, links[which]));
    rest = rest.slice(at + links[which].length);
  }
  links.forEach((l, i) => text.includes(l) || body.append("\n", link(i, t("subs.more"))));
  box.append(body, x);
  return box;
}

function renderNodes(st) {
  const typing = document.activeElement;
  if (typing?.matches("input.rename") && !typing.dataset.done) return; // redrawn when done
  if (dragging) return; // redrawn on drop
  const box = $("subs");
  box.replaceChildren();
  const many = st.subs.length > 1;
  for (const sub of st.subs) {
    const open = openState[sub.id] ?? (sub.selected || !many);
    const block = el("section", "sub" + (open ? " open" : "") + (sub.selected ? " selected" : ""));
    block.dataset.id = sub.id;

    const head = el("div", "sub-head");
    head.tabIndex = 0;
    const chev = el("span", "chev", open ? "▾" : "▸");
    const title = el("div", "sub-title");
    const name = el("span", "sub-name", sub.manual ? t("subs.manual") : sub.chain ? t("chains.title") : sub.name);
    const kind = { links: "sub.links", outbounds: "sub.outbounds", "full-config": "sub.full" }[sub.kind];
    let meta = sub.chain ? `${t("chains.count")}: ${sub.nodes.length}` : `${sub.nodes.length} ${t("subs.servers")} · ${t(kind)}`;
    if (sub.skipped) meta += ` · ${t("sub.skipped")}: ${sub.skipped}`;
    if (!sub.manual && !sub.chain) meta += sub.url ? ` · ${t("sub.updated")} ${ago(sub.updated)}` : ` · ${t("subs.pasted")}`;
    title.append(name, el("span", "sub-meta", meta));
    const info = subInfo(sub.info);
    if (info) title.append(info);
    if (sub.device) title.append(el("span", "sub-meta", `${t("sub.device")}: ${sub.device}`)); // has an ID of its own
    head.append(chev, title);
    if (sub.selected) head.append(el("span", "pill", t("subs.active")));
    const toggle = () => {
      openState[sub.id] = !open;
      saveOpenState();
      renderNodes(status);
    };
    head.onclick = toggle;
    head.onkeydown = (ev) => (ev.key === "Enter" || ev.key === " ") && (ev.preventDefault(), toggle());
    const refresh = () => act(() => api("RefreshSubscription", sub.id), "toast.subRefreshed");
    const support = () => askLink(sub.info.support, () => api("OpenSupport", sub.id, sub.info.support));
    // the list may have been redrawn since the menu opened: the name as it is now
    const rename = () => {
      const now = [...box.children].find((b) => b.dataset.id === sub.id)?.querySelector(".sub-name");
      if (now) startRename(now, sub);
    };
    const remove = () => act(() => api("DeleteSubscription", sub.id), "toast.subDeleted");
    const removeLabel = t(sub.manual || sub.chain ? "subs.deleteAll" : "subs.delete");
    // the same actions as in the opened subscription, and copying
    head.oncontextmenu = (ev) => {
      const items = [];
      if (sub.url) items.push([t("subs.refresh"), refresh]);
      if (sub.info?.support) items.push([t("subs.support"), support]);
      if (sub.url) items.push([t("ctx.copySub"), () => act(() => Clipboard.SetText(sub.url), "toast.copiedLinks")]);
      if (!sub.chain) items.push([t("ctx.copyAll"), () => copyLinks(sub.id, "")]);
      if (!sub.manual && !sub.chain) items.push([t("subs.rename"), rename]);
      items.push([removeLabel, remove, true]);
      ctxMenu(ev, items);
    };
    block.append(head);
    const message = sub.info?.message;
    if (message && hiddenMessages[sub.id] !== message) block.append(messageBox(sub.id, message, sub.info.links || []));

    if (open) {
      const body = el("div", "sub-body");
      const tools = el("div", "sub-tools");
      if (sub.url) {
        const r = el("button", "link", t("subs.refresh"));
        r.onclick = refresh;
        tools.append(r);
      }
      if (sub.info?.support) {
        const s = el("button", "link", t("subs.support"));
        s.title = sub.info.support;
        s.onclick = support;
        tools.append(s);
      }
      if (!sub.manual && !sub.chain) {
        const ren = el("button", "link", t("subs.rename"));
        ren.onclick = rename;
        tools.append(ren);
      }
      const del = el("button", "link danger", removeLabel);
      del.onclick = () => confirmClick(del, remove);
      tools.append(del);

      const list = el("ul", "nodes");
      const auto = sub.selected && st.selected === "auto";
      if (sub.can_auto) list.append(autoRow(sub, auto, st));
      sub.nodes.forEach((n, i) => {
        const chosen = sub.selected && n.tag === st.selected;
        const picked = auto && n.tag === st.auto_now;
        const li = el("li", "node" + (chosen ? " selected" : "") + (picked ? " auto-pick" : "") + (n.broken || n.refused ? " broken" : "") + (sub.chain ? " chain-node" : ""));
        li.tabIndex = 0;
        li.dataset.id = n.tag;
        const name = el("span", "name", n.tag);
        if (sub.chain && n.hops) {
          name.replaceChildren();
          name.title = n.tag;
          n.hops.forEach((h, j) => {
            if (j) name.append(" → ");
            if (h.country) name.append(flag(h.country));
            name.append(h.tag);
          });
        } else if (n.country) name.prepend(flag(n.country));
        let type = n.broken ? t("chains.broken") : picked ? `${n.type} · ${t("auto.short")}` : n.type;
        if (sub.chain && n.hops && !n.broken) type = `${n.hops.length} ${t("chains.servers")} · ${type}`;
        if (n.refused) {
          type = `${n.type} · ${t("servers.refused")}`;
          li.title = n.refused;
        }
        li.append(name, el("span", "type", type));
        const d = el("span", "delay", "—");
        if (n.delay > 0) {
          d.textContent = `${n.delay} ${t("servers.ms")}`;
          d.classList.add(n.delay < 100 ? "good" : n.delay < 250 ? "mid" : "bad");
        } else if (n.delay < 0) {
          d.textContent = t("servers.noReply");
          d.classList.add("bad");
        }
        li.append(d);
        if (sub.manual) li.append(nodeTools(sub, n, i));
        if (sub.chain) li.append(chainTools(n));
        if (!sub.chain) {
          li.oncontextmenu = (ev) => {
            const items = [[t("ctx.copyLink"), () => copyLinks(sub.id, n.tag)]];
            if (sub.manual) {
              items.push([t("ctx.edit"), () => startEditNode(li, sub, n)]);
              items.push([t("ctx.delete"), () => act(() => api("DeleteNode", sub.id, n.tag)), true]);
            }
            ctxMenu(ev, items);
          };
        }
        const pick = () => !chosen && !n.broken && act(() => api("SelectNode", sub.id, n.tag));
        li.onclick = pick;
        li.onkeydown = (ev) => (ev.key === "Enter" || ev.key === " ") && pick();
        list.append(li);
      });
      if (!sub.kind || sub.kind !== "full-config") {
        sortable(list, "li.node:not(.auto)", (tags) => act(() => api("SetNodeOrder", sub.id, tags)));
      }
      body.append(tools, list);
      block.append(body);
    }
    box.append(block);
  }
  sortable(box, "section.sub", (ids) => act(() => api("SetGroupOrder", ids)), ".sub-head");
  const total = st.subs.reduce((n, s) => n + s.nodes.length, 0);
  $("nodes-empty").hidden = st.subs.length > 0;
  if (!st.subs.length && $("import").hidden) showImport(true); // nothing yet: the form is open
  $("nodes-count").textContent = st.subs.length
    ? `${t("subs.count")} · ${st.subs.length} · ${t("servers.count")} · ${total}`
    : "";
  $("ping").hidden = total === 0;
  $("pending-note").hidden = !st.pending_servers || st.pending_change;
  $("pending-change").hidden = !st.pending_change;
}

// Drag to reorder: items move once the mouse is pressed and moved a few
// pixels (a click stays a click); the new order goes to save on release.
// handle: where an item can be grabbed (the whole item by default).
let dragging = false;
function sortable(box, selector, save, handle) {
  box.addEventListener("pointerdown", (ev) => {
    if (ev.button !== 0 || ev.target.closest("button, input, a")) return;
    const item = ev.target.closest(selector);
    if (!item || item.parentElement !== box || (handle && !ev.target.closest(handle))) return;
    const startY = ev.clientY;
    const before = [...box.children].filter((c) => c.matches(selector)).map((c) => c.dataset.id);
    let moved = false;
    const move = (e) => {
      if (!moved) {
        if (Math.abs(e.clientY - startY) < 6) return;
        moved = dragging = true;
        item.classList.add("dragging");
        document.body.classList.add("drag-on");
      }
      e.preventDefault();
      const items = [...box.children].filter((c) => c.matches(selector) && c !== item);
      const after = items.find((c) => {
        const r = c.getBoundingClientRect();
        return e.clientY < r.top + r.height / 2;
      });
      if (after) {
        if (item.nextElementSibling !== after) box.insertBefore(item, after);
      } else if (items.length) {
        const last = items[items.length - 1];
        if (last.nextElementSibling !== item) last.after(item);
      }
    };
    const up = async () => {
      removeEventListener("pointermove", move);
      removeEventListener("pointerup", up);
      removeEventListener("pointercancel", up);
      if (!moved) return;
      // the click that follows the release is not a pick
      const eat = (e) => (e.stopPropagation(), e.preventDefault());
      addEventListener("click", eat, { capture: true, once: true });
      setTimeout(() => removeEventListener("click", eat, true), 0); // released elsewhere: no click comes
      item.classList.remove("dragging");
      document.body.classList.remove("drag-on");
      const order = [...box.children].filter((c) => c.matches(selector)).map((c) => c.dataset.id);
      dragging = false;
      // saved: the new status redraws the list; refused: back as it was
      if (JSON.stringify(order) !== JSON.stringify(before) && !(await save(order))) renderNodes(status);
    };
    addEventListener("pointermove", move);
    addEventListener("pointerup", up);
    addEventListener("pointercancel", up);
  });
}

// "Auto": the core tests the subscription's servers and uses the fastest.
function autoRow(sub, chosen, st) {
  const li = el("li", "node auto" + (chosen ? " selected" : ""));
  li.tabIndex = 0;
  li.title = t("auto.hint");
  li.append(el("span", "name", t("auto.name")), el("span", "type", t("auto.type")));
  li.append(el("span", "delay", chosen && st.auto_now ? `→ ${st.auto_now}` : ""));
  const pick = () => !chosen && act(() => api("SelectNode", sub.id, "auto"));
  li.onclick = pick;
  li.onkeydown = (ev) => (ev.key === "Enter" || ev.key === " ") && pick();
  return li;
}

// flag of the country a server exits in (from the ping test); the code
// if there's no picture for it. T1 is Cloudflare's code for the Tor
// network: a plain "Tor", as their logo needs their permission.
function flag(code) {
  const img = el("img", "flag");
  img.src = `flags/${code}.svg`;
  img.alt = code;
  if (code === "T1") img.alt = img.title = "Tor";
  else try {
    img.title = new Intl.DisplayNames([document.documentElement.lang || "en"], { type: "region" }).of(code);
  } catch {
    img.title = code;
  }
  img.onerror = () => img.replaceWith(el("span", "flag-code", code));
  return img;
}

// Servers of the manual group move and delete one by one.
function nodeTools(sub, n, i) {
  const tools = el("span", "node-tools");
  const btn = (text, title, disabled, fn) => {
    const b = el("button", "icon", text);
    b.title = t(title);
    b.disabled = disabled;
    b.onclick = (ev) => {
      ev.stopPropagation();
      fn(b);
    };
    tools.append(b);
  };
  btn("×", "subs.deleteServer", false, (b) => confirmClick(b, () => act(() => api("DeleteNode", sub.id, n.tag))));
  return tools;
}

// A chain is edited or deleted by its name.
function chainTools(n) {
  const tools = el("span", "node-tools");
  const e = el("button", "icon", "✎");
  e.title = t("chains.edit");
  e.onclick = (ev) => {
    ev.stopPropagation();
    openChainForm(n);
  };
  tools.append(e);
  const b = el("button", "icon", "×");
  b.title = t("chains.delete");
  b.onclick = (ev) => {
    ev.stopPropagation();
    confirmClick(b, () => act(() => api("DeleteChain", n.tag)));
  };
  tools.append(b);
  return tools;
}

// ---------- proxy chains: entry -> … -> exit ----------

let chainServers = [];
let chainEditing = ""; // the name of the chain being edited, "" for a new one

// One select per server of the chain; the first is the entry, the last the
// exit, any number in between.
function chainHopRow(selected) {
  const row = el("div", "chain-hop");
  const label = el("span", "small muted");
  const select = el("select");
  select.replaceChildren(...chainServers.map((s) => Object.assign(el("option", "", s.label), { value: s.value })));
  select.selectedIndex = selected;
  const remove = el("button", "icon", "×");
  remove.type = "button";
  remove.title = t("chains.removeHop");
  remove.onclick = () => {
    row.remove();
    renumberChainHops();
  };
  row.append(label, select, remove);
  return row;
}

function renumberChainHops() {
  const rows = [...$("chain-hops").children];
  rows.forEach((row, i) => {
    const key = i === 0 ? "chains.entry" : i === rows.length - 1 ? "chains.exit" : "chains.via";
    row.firstChild.textContent = `${i + 1}. ${t(key)}`;
    row.lastChild.hidden = rows.length <= 2; // two servers at least
  });
}

$("chain-add").onclick = () => {
  if (!$("chain-form").hidden && !chainEditing) return ($("chain-form").hidden = true);
  openChainForm(null);
};

// openChainForm opens the form for a new chain, or for chain (a node of the
// chains group) with its servers in place.
function openChainForm(chain) {
  const form = $("chain-form");
  chainServers = [];
  for (const sub of status.subs) {
    if (sub.chain || sub.kind === "full-config") continue;
    const group = sub.manual ? t("subs.manual") : sub.name;
    for (const n of sub.nodes) {
      chainServers.push({ value: JSON.stringify({ sub: sub.id, tag: n.tag }), label: `${group} · ${n.tag} (${n.type})` });
    }
  }
  if (chainServers.length < 2) return toast(t("chains.needTwo"), true);
  chainEditing = chain ? chain.tag : "";
  const index = (h) => chainServers.findIndex((s) => s.value === JSON.stringify({ sub: h.sub, tag: h.tag }));
  const rows = chain ? chain.hops.map((h) => chainHopRow(Math.max(0, index(h)))) : [chainHopRow(0), chainHopRow(1)];
  $("chain-hops").replaceChildren(...rows);
  renumberChainHops();
  form.querySelector('[data-i18n="chains.new"]').textContent = chain ? `${t("chains.editing")}: ${chain.tag}` : t("chains.new");
  form.querySelector('[type="submit"]').textContent = t(chain ? "set.save" : "chains.create");
  form.hidden = false;
  form.scrollIntoView({ block: "nearest" });
}
$("chain-hop-add").onclick = () => {
  const rows = $("chain-hops").children;
  $("chain-hops").append(chainHopRow(Math.min(rows.length, chainServers.length - 1)));
  renumberChainHops();
};
$("chain-cancel").onclick = () => {
  $("chain-form").hidden = true;
  chainEditing = "";
};
$("chain-form").onsubmit = async (ev) => {
  ev.preventDefault();
  const hops = [...$("chain-hops").querySelectorAll("select")].map((s) => JSON.parse(s.value));
  const done = chainEditing
    ? await act(() => api("EditChain", chainEditing, hops), "toast.subSettings")
    : await act(() => api("AddChain", hops), "toast.chainAdded");
  if (done) {
    chainEditing = "";
    $("chain-form").hidden = true;
    openState.chains = true;
    saveOpenState();
  }
};

// startRename turns the subscription name into an input; Enter saves.
// A server of the manual group is edited as its link, in its row.
async function startEditNode(li, sub, n) {
  const link = await act(() => api("ShareLinks", sub.id, n.tag));
  if (!link) return;
  const input = el("input", "rename node-edit");
  input.value = link;
  input.spellcheck = false;
  input.onclick = (ev) => ev.stopPropagation();
  let done = false;
  const finish = async (save) => {
    if (done) return;
    done = true;
    input.dataset.done = "1";
    const v = input.value.trim();
    if (save && v && v !== link) {
      if (await act(() => api("EditNode", sub.id, n.tag, v), "toast.serverEdited")) return;
      done = false; // the link is wrong: left open to fix
      delete input.dataset.done;
      input.focus();
      return;
    }
    renderNodes(status);
  };
  input.onkeydown = (ev) => {
    ev.stopPropagation();
    if (ev.key === "Escape") finish(false);
    if (ev.key === "Enter") finish(true);
  };
  input.onblur = () => finish(true);
  li.onclick = li.onkeydown = li.oncontextmenu = null;
  li.replaceChildren(input);
  input.focus();
  input.select();
}

function startRename(nameEl, sub) {
  const input = el("input", "rename");
  input.value = sub.name;
  input.onclick = (ev) => ev.stopPropagation();
  let done = false;
  const finish = (save) => {
    if (done) return;
    done = true;
    input.dataset.done = "1";
    const v = input.value.trim();
    if (save && v && v !== sub.name) act(() => api("RenameSubscription", sub.id, v), "toast.subRenamed");
    else renderNodes(status);
  };
  input.onkeydown = (ev) => {
    ev.stopPropagation();
    if (ev.key === "Escape") finish(false);
    if (ev.key === "Enter") finish(true);
  };
  input.onblur = () => finish(true);
  nameEl.replaceWith(input);
  input.focus();
  input.select();
}

$("import").onsubmit = async (ev) => {
  ev.preventDefault();
  const input = $("import-input").value.trim();
  if (!input) return;
  const btn = ev.submitter || ev.target.querySelector("button");
  btn.disabled = true;
  const r = await act(() => api("ImportSubscription", input));
  btn.disabled = false;
  if (r) {
    $("import-input").value = "";
    let msg = `${r.name || t("subs.manual")}: ${t("toast.imported")} ${r.nodes}`;
    openState[r.sub_id] = true;
    saveOpenState();
    if (r.skipped?.length) msg += `, ${t("toast.skipped")}: ${r.skipped.length} (${r.skipped[0].reason})`;
    toast(msg);
    showImport(false);
  }
};


$("ping").onclick = async () => {
  $("ping").disabled = true;
  $("ping").textContent = t("servers.pinging");
  await act(() => api("PingNodes"));
  $("ping").disabled = false;
  $("ping").textContent = t("servers.ping");
};

$("ks-unblock").onclick = () => act(() => api("Disconnect"));
$("ks-reconnect").onclick = () => act(() => api("ReconnectNow"));

// countdown of the automatic reconnect
let retryUntil = 0;
function showRetry() {
  const parts = [];
  if (retryUntil) parts.push(t("ks.retrying", { n: Math.max(0, Math.ceil((retryUntil - Date.now()) / 1000)) }));
  if (status?.kill_switch) parts.push(t("ks.text"));
  $("ks-text").textContent = parts.join(" ");
}
setInterval(() => retryUntil && showRetry(), 500);

$("connect").onclick = async () => {
  const running = ["running", "starting", "checking"].includes(status?.state) || status?.reconnecting;
  busy = true;
  $("connect").disabled = true;
  await act(() => api(running ? "Disconnect" : "Connect"));
  busy = false;
  render(await api("Status"));
};

// ---------- routing: views ----------

let view = "main"; // main | profile | rule
let profileID = null; // profile open in the editor
let ruleIndex = null; // rule open in the editor, -1 = new

function showView(v) {
  view = v;
  $("routing-main").hidden = v !== "main";
  $("profile-view").hidden = v !== "profile";
  $("rule-editor").hidden = v !== "rule";
  if (v === "profile" && status && currentProfile()) renderProfile(status); // a rule just saved
  $("tab-settings").parentElement.scrollTop = 0;
}

const savedProfile = () => status.profiles.find((p) => p.id === profileID);
// The open profile is edited as a copy (draft): the core restarts only when
// it is saved, not on each moved or switched rule.
let draft = null;
let draftDirty = false;
const currentProfile = () => (savedProfile() ? draft : null);

function renderSettings(st) {
  // the DNS fields show what is saved, unless the user is typing there
  for (const [id, v] of [["dns-remote", st.settings.remote_dns], ["dns-direct", st.settings.direct_dns]]) {
    if (document.activeElement !== $(id)) $(id).value = v || "";
  }
  $("socks-url").value = st.socks_url;
  const proxyOnly = !!st.settings.proxy_only;
  for (const b of $("mode").children) b.classList.toggle("on", (b.dataset.v === "proxy") === proxyOnly);
  $("mode-hint").textContent = t(proxyOnly ? "set.modeProxyHint" : "set.modeTunHint");
  $("proxy-box").hidden = !proxyOnly;
  $("s-autostart").checked = st.autostart;
  $("s-mtu").value = String(st.settings.mtu);
  $("s-stack").value = st.settings.stack;
  $("s-vless-core").value = st.settings.vless_core;
  const set = st.settings;
  $("s-tz").checked = set.tz_sync;
  $("logs-file").checked = set.log_file;
  $("s-tz-note").textContent = set.tz_err || (set.tz_now ? `${t("set.tzNow")}: ${set.tz_now}` : t("set.tzHint"));
  $("s-tz-note").classList.toggle("bad", !!set.tz_err);
  $("s-region").checked = set.region_sync;
  $("s-region-note").textContent = set.region_err || (set.region_now ? `${t("set.tzNow")}: ${set.region_now}` : t("set.regionHint"));
  $("s-region-note").classList.toggle("bad", !!set.region_err);
  $("s-sub-auto").checked = set.sub_auto_update;
  // the interval in the biggest unit it divides into
  if (document.activeElement !== $("s-sub-n")) {
    const m = set.sub_minutes;
    const unit = m % 1440 === 0 ? 1440 : m % 60 === 0 ? 60 : 1;
    $("s-sub-n").value = String(m / unit);
    $("s-sub-unit").value = String(unit);
  }
  $("s-sub-hours-row").hidden = !set.sub_auto_update;
  $("s-sub-tunnel").checked = !set.sub_direct;
  $("s-device").checked = set.send_device;
  $("s-device-box").hidden = !set.send_device;
  $("s-own-device").checked = set.own_device;
  $("s-device-model").placeholder = set.device_name;
  if (document.activeElement !== $("s-device-model")) $("s-device-model").value = set.device_model;
  $("s-sub-ua").placeholder = set.sub_default_ua;
  if (document.activeElement !== $("s-sub-ua")) $("s-sub-ua").value = set.sub_user_agent;
  for (const b of $("lang").children) b.classList.toggle("on", b.dataset.v === st.language);

  const list = $("profiles");
  list.replaceChildren();
  for (const p of st.profiles) {
    const active = p.id === st.active_profile;
    const li = el("li", "profile" + (active ? " active" : ""));
    li.tabIndex = 0;
    li.append(el("span", "name", p.name));
    if (active) li.append(el("span", "pill", t("set.active")));
    else {
      const use = el("button", "btn small", t("set.use"));
      use.onclick = (ev) => {
        ev.stopPropagation();
        act(() => api("SetActiveProfile", p.id));
      };
      li.append(use);
    }
    const enabled = p.rules.filter((r) => r.enabled).length;
    li.append(el("span", "meta mono dim", p.rules.length ? `${enabled}/${p.rules.length} ${t("set.rulesN")}` : t("set.noRules")));
    li.onclick = () => openProfile(p.id);
    li.onkeydown = (ev) => ev.key === "Enter" && openProfile(p.id);
    list.append(li);
  }

  renderLists(st.lists, st.state === "running");

  if (view === "profile") {
    if (currentProfile()) renderProfile(st);
    else showView("main"); // deleted meanwhile
  }
}

// geosite/geoip lists: how many, how fresh; refreshed daily while connected
function renderLists(l, running) {
  let info;
  if (!l.total) info = t("lists.none");
  else {
    const parts = [String(l.total)];
    if (l.updated) parts.push(`${t("lists.updated")} ${ago(l.updated)}`);
    if (l.missing) parts.push(`${t("lists.missing")}: ${l.missing}`);
    if (l.busy) parts.push(t("lists.busy"));
    info = parts.join(" · ");
  }
  $("lists-info").textContent = info;
  $("lists-update").hidden = !l.total;
  $("lists-update").disabled = l.busy || !running;
  $("lists-update").title = running ? "" : t("lists.connectFirst");
  $("lists-error").hidden = !l.error;
  $("lists-error").textContent = l.error || "";
  $("lists-in-use").hidden = !l.in_use.length;
  $("lists-in-use").textContent = `${t("lists.inUse")}: ${l.in_use.join(", ")}`;
  $("custom-name").placeholder = t("custom.name");
  const ul = $("custom-lists");
  ul.replaceChildren();
  for (const c of l.custom) {
    const li = el("li");
    const text = el("span", "cl-text");
    text.append(el("span", "mono small", "list:" + c.name), el("span", "cl-url mono small dim", c.url));
    text.title = c.url;
    const del = el("button", "icon", "×");
    del.title = t("subs.delete");
    del.onclick = () => confirmClick(del, () => act(() => api("DeleteCustomList", c.name)));
    li.append(text, del);
    ul.append(li);
  }
  if (!l.custom.length) ul.append(el("li", "muted small", t("custom.none")));
}
$("custom-add").onclick = () => {
  $("custom-form").hidden = !$("custom-form").hidden;
  if (!$("custom-form").hidden) $("custom-name").focus();
};
$("custom-form").onsubmit = async (ev) => {
  ev.preventDefault();
  const name = $("custom-name").value.trim().toLowerCase();
  if (await act(() => api("AddCustomList", name, $("custom-url").value.trim()), "custom.added")) {
    $("custom-name").value = $("custom-url").value = "";
    $("custom-form").hidden = true;
  }
};
$("lists-update").onclick = () => act(() => api("UpdateRuleSets"), "lists.done");

$("tab-dns").onsubmit = (ev) => {
  ev.preventDefault();
  act(() => api("SetDNS", $("dns-remote").value, $("dns-direct").value), "toast.dns");
};

// settings: System | DNS | Routing | Subscriptions
$("set-tabs").onclick = (ev) => {
  const v = ev.target.dataset?.v;
  if (!v) return;
  for (const b of $("set-tabs").children) b.setAttribute("aria-selected", b.dataset.v === v);
  $("settings-main").hidden = v !== "system";
  $("tab-dns").hidden = v !== "dns";
  $("tab-routing").hidden = v !== "routing";
  $("settings-subs").hidden = v !== "subs";
};
async function saveSubSettings(ok = "toast.subSettings") {
  const set = status.settings;
  const minutes = Math.round(Number($("s-sub-n").value) * Number($("s-sub-unit").value));
  const r = await act(() => api("SetSubSettings", $("s-sub-auto").checked, minutes,
    !$("s-sub-tunnel").checked, $("s-sub-ua").value), ok);
  if (!r) render(await api("Status"));
  return r;
}
// the switch keeps the saved name: one being typed may not be valid
async function saveDevice(model) {
  if (!(await act(() => api("SetDevice", $("s-device").checked, model), "toast.subSettings"))) render(await api("Status"));
}
$("s-device").onchange = () => saveDevice(status.settings.device_model);
$("s-own-device").onchange = async (ev) => {
  if (!(await act(() => api("SetOwnDevice", ev.target.checked), "toast.subSettings"))) render(await api("Status"));
};
$("s-device-save").onclick = () => saveDevice($("s-device-model").value);
$("s-device-model").onkeydown = (ev) => ev.key === "Enter" && saveDevice(ev.target.value);
for (const [id, twoWords] of [["s-device-words", true], ["s-device-number", false]]) {
  $(id).onclick = () => act(() => api("NewDeviceName", twoWords), "toast.subSettings");
}
$("s-sub-auto").onchange = () => saveSubSettings();
$("s-sub-n").onchange = () => saveSubSettings();
$("s-sub-unit").onchange = () => saveSubSettings();
$("s-sub-tunnel").onchange = () => saveSubSettings();
$("s-region").onchange = async (ev) => {
  if (!(await act(() => api("SetRegionSync", ev.target.checked)))) render(await api("Status"));
};
$("s-tz").onchange = async (ev) => {
  if (!(await act(() => api("SetTimeZoneSync", ev.target.checked)))) render(await api("Status"));
};

// ---------- backup file, links ----------

$("backup-save").onclick = async () => {
  const path = await act(() => api("SaveBackupFile"));
  if (path) toast(t("backup.saved"));
};
const loadBackup = (b) =>
  confirmClick(b, async () => {
    if (await act(() => api("LoadBackupFile"))) toast(t("backup.loaded"));
  });
$("backup-load").onclick = (ev) => loadBackup(ev.currentTarget);
$("backup-load2").onclick = (ev) => loadBackup(ev.currentTarget);

// a small menu where the right button was pressed
function ctxMenu(ev, items) {
  ev.preventDefault();
  ev.stopPropagation();
  const m = $("ctx-menu");
  m.replaceChildren(
    ...items.map(([label, fn, sure]) => {
      const b = el("button", sure ? "danger" : "", label);
      b.onclick = (e) => {
        if (sure && !b.dataset.armed) {
          e.stopPropagation(); // stays open for the second click
          confirmClick(b, () => {});
          return;
        }
        m.hidden = true;
        fn();
      };
      return b;
    }),
  );
  m.hidden = false;
  const x = Math.min(ev.clientX, innerWidth - m.offsetWidth - 8);
  const y = Math.min(ev.clientY, innerHeight - m.offsetHeight - 8);
  m.style.left = `${Math.max(8, x)}px`;
  m.style.top = `${Math.max(8, y)}px`;
}
document.addEventListener("click", () => ($("ctx-menu").hidden = true));
document.addEventListener("keydown", (ev) => ev.key === "Escape" && ($("ctx-menu").hidden = true));
const copyLinks = (sub, tag) =>
  act(async () => Clipboard.SetText(await api("ShareLinks", sub, tag)), "toast.copiedLinks");
$("s-sub-ua-save").onclick = () => saveSubSettings();
$("s-sub-ua").onkeydown = (ev) => ev.key === "Enter" && saveSubSettings();
$("pending-reconnect").onclick = () => act(() => api("Reconnect"));

$("lang").onclick = (ev) => {
  const v = ev.target.dataset?.v;
  if (v && v !== status.language) act(() => api("SetLanguage", v));
};
$("s-mtu").onchange = async (ev) => {
  if (!(await act(() => api("SetMTU", Number(ev.target.value)), "toast.mtu"))) render(await api("Status"));
};
$("s-vless-core").onchange = async (ev) => {
  if (!(await act(() => api("SetVLESSCore", ev.target.value), "toast.vlessCore"))) render(await api("Status"));
};
$("s-stack").onchange = async (ev) => {
  if (!(await act(() => api("SetStack", ev.target.value), "toast.stack"))) render(await api("Status"));
};
$("mode").onclick = (ev) => {
  const v = ev.target.dataset?.v;
  if (v) act(() => api("SetProxyOnly", v === "proxy"));
};
$("copy-socks").onclick = () => act(() => Clipboard.SetText($("socks-url").value), "toast.copied");
$("regen").onclick = () => act(() => api("RegenerateSocksPassword"), "toast.pwChanged");
$("s-autostart").onchange = (ev) =>
  act(() => api("SetAutostart", ev.target.checked), ev.target.checked ? "toast.autostartOn" : "toast.autostartOff");

// ---------- profiles ----------

function openProfile(id) {
  profileID = id;
  resetDraft();
  renderProfile(status);
  showView("profile");
}

$("profile-new").onclick = async () => {
  const id = await act(() => api("SaveProfile", { id: "", name: t("prof.newName"), rules: [] }));
  if (typeof id !== "string") return;
  render(await api("Status")); // the new profile is in it
  openProfile(id);
};
$("profile-back").onclick = () => {
  if (!draftDirty) return showView("main");
  confirmClick($("profile-back"), () => {
    resetDraft(); // the changes are dropped
    showView("main");
  });
};

function resetDraft() {
  draft = structuredClone(savedProfile());
  draftDirty = false;
}

// saveProfile applies a change to the draft; "Save" sends it.
function saveProfile(change) {
  change(draft);
  draftDirty = true;
  renderProfile(status);
  return true;
}

async function saveDraft() {
  $("profile-save").disabled = true;
  const ok = await act(() => api("SaveProfile", draft), "toast.profileSaved");
  $("profile-save").disabled = false;
  if (ok) {
    status = await api("Status");
    resetDraft();
    render(status);
  }
  return ok;
}
$("profile-save").onclick = saveDraft;

const ACTIONS = { proxy: "act.proxy", direct: "act.direct", block: "act.block", server: "act.server" };

// Servers a rule can send traffic through: every server of the
// subscriptions the template takes, and the chains.
function ruleServers(st) {
  const out = [];
  for (const sub of st.subs) {
    if (sub.kind === "full-config") continue;
    const group = sub.chain ? t("chains.title") : sub.manual ? t("subs.manual") : sub.name;
    for (const n of sub.nodes) {
      if (n.broken) continue;
      out.push({ sub: sub.id, tag: n.tag, label: `${group} · ${n.tag}` });
    }
  }
  return out;
}

// serverOf: the rule's server as listed, or null when it is gone.
const serverOf = (st, r) => r.server && ruleServers(st).find((s) => s.sub === r.server.sub && s.tag === r.server.tag);

function ruleSummary(r) {
  const parts = [];
  const list = (arr) => {
    if (arr?.length) parts.push(arr.length <= 2 ? arr.join(", ") : `${arr[0]} ${t("rule.more", { n: arr.length - 1 })}`);
  };
  list(r.domains);
  list(r.ips);
  if (r.ports?.length) parts.push(`${t("rule.ports.")} ${r.ports.join(", ")}`);
  list(r.processes);
  if (r.protocols?.length) parts.push(r.protocols.join(", "));
  if (r.network) parts.push(r.network.toUpperCase());
  return parts.join(" · ") || t("rule.noConditions");
}

const ruleLists = (r) =>
  [...(r.domains || []), ...(r.ips || [])]
    .filter((v) => /^(rf-)?geo(site|ip):/.test(v))
    .map((v) => v.replace(":", "-"));

function renderProfile(st) {
  if (dragging) return; // redrawn on drop
  const p = currentProfile();
  const active = p.id === st.active_profile;
  $("profile-save").hidden = !draftDirty;
  $("profile-unsaved").hidden = !draftDirty;
  if (document.activeElement !== $("p-name")) $("p-name").value = p.name;
  $("p-remote-dns").checked = p.remote_dns_for_all;
  $("profile-active").hidden = !active;
  $("profile-use").hidden = active;

  const list = $("rules");
  list.replaceChildren();
  p.rules.forEach((rule, i) => {
    const li = el("li", "rule" + (rule.enabled ? "" : " disabled"));
    li.dataset.id = String(i);
    li.title = t("prof.drag");
    const num = el("span", "num", String(i + 1).padStart(2, "0"));

    const body = el("div", "rule-body");
    const head = el("div", "rule-head");
    head.append(el("span", "rule-name", rule.name || t("rule.noName")));
    if (rule.action === "server") {
      const tag = el("span", "action server", rule.server?.tag || "?");
      if (!serverOf(st, rule)) {
        tag.classList.add("gone");
        tag.textContent = `${rule.server?.tag || "?"} · ${t("rule.serverGone")}`;
      }
      tag.title = tag.textContent;
      head.append(tag);
    } else {
      head.append(el("span", "action " + rule.action, t(ACTIONS[rule.action])));
    }
    const missing = ruleLists(rule).some((tag) => st.missing_lists.includes(tag));
    if (active && missing && st.state === "running") head.append(el("span", "pill-outline", t("prof.listsMissing")));
    body.append(head, el("div", "rule-sum", ruleSummary(rule)));
    body.onclick = () => openRule(i);

    const tools = el("div", "rule-tools");
    const toggle = el("input", "switch");
    toggle.type = "checkbox";
    toggle.checked = rule.enabled;
    toggle.title = t(rule.enabled ? "prof.ruleOff" : "prof.ruleOn");
    toggle.onchange = () => saveProfile((pp) => (pp.rules[i].enabled = toggle.checked));
    tools.append(toggle);

    li.append(num, body, tools);
    list.append(li);
  });
  $("rules-empty").hidden = p.rules.length > 0;
}
sortable($("rules"), "li.rule", (order) => saveProfile((p) => (p.rules = order.map((i) => p.rules[+i]))));

$("p-name").onchange = () => {
  const name = $("p-name").value.trim();
  if (name && name !== currentProfile().name) saveProfile((p) => (p.name = name));
};
$("p-remote-dns").onchange = (ev) => saveProfile((p) => (p.remote_dns_for_all = ev.target.checked));
$("profile-use").onclick = async () => {
  if (draftDirty && !(await saveDraft())) return;
  act(() => api("SetActiveProfile", profileID));
};
$("profile-delete").onclick = () =>
  confirmClick($("profile-delete"), async () => {
    if (await act(() => api("DeleteProfile", profileID), "toast.profileDeleted")) showView("main");
  });
$("p-template").onclick = async () => {
  const tpl = (await act(() => api("ProfileTemplates")))?.find((p) => p.rules.length);
  if (!tpl) return;
  saveProfile((p) => {
    p.rules = [...p.rules, ...tpl.rules];
    p.remote_dns_for_all = tpl.remote_dns_for_all;
  });
};
$("rule-add").onclick = () => openRule(-1);

// ---------- export / import of profiles ----------

// popMenu shows a small menu under a button; it closes on a pick, a click
// elsewhere or Esc. items: [{label, run}]; extra: an element above them.
function popMenu(anchor, items, extra) {
  document.querySelector(".popmenu")?.remove();
  const box = el("div", "popmenu");
  if (extra) box.append(extra);
  for (const it of items) {
    const b = el("button", "", it.label);
    b.type = "button";
    b.onclick = () => {
      close();
      it.run();
    };
    box.append(b);
  }
  const r = anchor.getBoundingClientRect();
  box.style.top = `${r.bottom + 6}px`;
  box.style.right = `${Math.max(8, document.documentElement.clientWidth - r.right)}px`;
  document.body.append(box);
  const outside = (ev) => !box.contains(ev.target) && ev.target !== anchor && close();
  const esc = (ev) => ev.key === "Escape" && close();
  function close() {
    box.remove();
    document.removeEventListener("mousedown", outside);
    document.removeEventListener("keydown", esc);
  }
  setTimeout(() => {
    document.addEventListener("mousedown", outside);
    document.addEventListener("keydown", esc);
  });
  box.querySelector("button")?.focus();
}

const hasPaths = (p) => p.rules.some((r) => (r.processes || []).some((x) => /[\\/]/.test(x)));

$("profile-export").onclick = () => {
  const p = currentProfile();
  let noPaths = null;
  let extra = null;
  if (hasPaths(p)) {
    extra = el("label", "popmenu-check");
    noPaths = el("input");
    noPaths.type = "checkbox";
    noPaths.checked = true;
    extra.append(noPaths, document.createTextNode(t("share.noPaths")));
  }
  const without = () => !!noPaths?.checked;
  const toFile = async () => {
    const path = await act(() => api("SaveProfileFile", p.id, without()));
    if (typeof path === "string" && path) toast(t("share.saved"));
    return path;
  };
  const toClipboard = async () => {
    const text = await act(() => api("ExportProfile", p.id, without()));
    if (typeof text === "string" && (await act(() => Clipboard.SetText(text)))) toast(t("share.copied"));
  };
  popMenu($("profile-export"), [
    { label: t("share.file"), run: toFile },
    { label: t("share.clipboard"), run: toClipboard },
    { label: t("share.both"), run: async () => { await toClipboard(); await toFile(); } },
  ], extra);
};

$("profile-import").onclick = () =>
  popMenu($("profile-import"), [
    { label: t("share.fromFile"), run: () => importProfiles(() => api("ImportProfilesFile")) },
    {
      label: t("share.fromClipboard"),
      run: async () => {
        const text = await act(() => Clipboard.Text());
        if (typeof text !== "string" || !text.trim()) return toast(t("share.emptyClipboard"), true);
        importProfiles(() => api("ImportProfiles", text));
      },
    },
  ]);

async function importProfiles(fn) {
  const r = await act(fn);
  if (!r || r === true) return; // cancelled or failed (the error is in a toast)
  toast(`${t("share.added")}: ${r.names.join(", ")}`);
  const notes = r.skipped || [];
  $("import-notes").hidden = notes.length === 0;
  if (notes.length) {
    $("import-notes-title").textContent = `${t("share.skipped")}: ${notes.length}`;
    $("import-notes-list").replaceChildren(...notes.map((n) => el("li", "", n)));
  }
}
$("import-notes-close").onclick = () => ($("import-notes").hidden = true);

// ---------- rule editor ----------

const PROTOCOLS = ["http", "tls", "quic", "dns", "stun", "bittorrent", "dtls", "ssh", "rdp", "ntp"];
for (const p of PROTOCOLS) {
  const lab = el("label", "chip");
  const cb = el("input");
  cb.type = "checkbox";
  cb.value = p;
  lab.append(cb, document.createTextNode(p));
  $("e-protocols").append(lab);
}

function setAction(v) {
  for (const b of $("e-action").children) b.classList.toggle("on", b.dataset.v === v);
  $("e-action").dataset.value = v;
  $("e-server-field").hidden = v !== "server";
}

// fillServers lists the servers in the editor, the rule's own first if it
// is gone (so saving keeps it).
function fillServers(r) {
  const list = ruleServers(status).map((s) => ({ ...s, value: JSON.stringify({ sub: s.sub, tag: s.tag }) }));
  const cur = r.server ? JSON.stringify({ sub: r.server.sub, tag: r.server.tag }) : "";
  if (cur && !list.some((s) => s.value === cur)) list.unshift({ value: cur, label: `${r.server.tag} ${t("rule.serverGoneOpt")}` });
  $("e-server").replaceChildren(...list.map((s) => Object.assign(el("option", "", s.label), { value: s.value })));
  if (cur) $("e-server").value = cur;
}
for (const b of $("e-action").children) b.onclick = () => setAction(b.dataset.v);

function openRule(i) {
  ruleIndex = i;
  const r = i >= 0 ? currentProfile().rules[i] : { name: "", enabled: true, action: "direct" };
  $("editor-title").textContent = t(i >= 0 ? "rule.edit" : "rule.new");
  $("e-name").value = r.name || "";
  fillServers(r);
  setAction(r.action);
  $("e-domains").value = (r.domains || []).join("\n");
  $("e-ips").value = (r.ips || []).join("\n");
  $("e-ports").value = (r.ports || []).join(", ");
  $("e-procs").value = (r.processes || []).join("\n");
  for (const cb of $("e-protocols").querySelectorAll("input")) cb.checked = (r.protocols || []).includes(cb.value);
  $("e-network").value = r.network || "";
  $("editor-delete").hidden = i < 0;
  showView("rule");
  $("e-name").focus();
}

$("editor-cancel").onclick = () => showView("profile");

// Explorer: add picked programs or a folder to the Apps field
async function pickApps(folder) {
  const paths = await act(() => api("PickApps", folder));
  if (!Array.isArray(paths) || !paths.length) return;
  const cur = $("e-procs").value.split("\n").map((v) => v.trim()).filter(Boolean);
  for (const p of paths) if (!cur.some((c) => c.toLowerCase() === p.toLowerCase())) cur.push(p);
  $("e-procs").value = cur.join("\n");
}
$("pick-files").onclick = () => pickApps(false);
$("pick-folder").onclick = () => pickApps(true);

$("rule-editor").onsubmit = async (ev) => {
  ev.preventDefault();
  const i = ruleIndex;
  const rule = {
    name: $("e-name").value.trim(),
    enabled: i >= 0 ? currentProfile().rules[i].enabled : true,
    action: $("e-action").dataset.value,
    domains: splitList($("e-domains").value, false), // regexps may contain commas
    ips: splitList($("e-ips").value, true),
    ports: splitList($("e-ports").value, true),
    processes: splitList($("e-procs").value, false),
    protocols: [...$("e-protocols").querySelectorAll("input:checked")].map((c) => c.value),
    network: $("e-network").value,
  };
  if (rule.action === "server") {
    if (!$("e-server").value) return toast(t("rule.noServer"), true);
    rule.server = JSON.parse($("e-server").value);
  }
  saveProfile((p) => (i >= 0 ? (p.rules[i] = rule) : p.rules.push(rule)));
  showView("profile");
};

$("editor-delete").onclick = async () => {
  const i = ruleIndex;
  saveProfile((p) => p.rules.splice(i, 1));
  showView("profile");
};

// ---------- tabs ----------

for (const tab of document.querySelectorAll("[data-tab]")) {
  tab.onclick = () => {
    for (const x of document.querySelectorAll("[data-tab]")) {
      const on = x === tab;
      x.setAttribute("aria-selected", on);
      $("tab-" + x.dataset.tab).hidden = !on;
    }
    clearInterval(connsTimer);
    if (tab.dataset.tab === "conns") {
      loadConns();
      connsTimer = setInterval(loadConns, 2000);
    }
    if (tab.dataset.tab === "logs") { loadLogs(); loadAppLogs(); }
  };
}

// ---------- connections ----------

async function loadConns() {
  let r;
  try { r = await api("Connections"); } catch { return; }
  const list = $("conns");
  list.replaceChildren();
  const conns = (r.connections || []).sort((a, b) => Date.parse(b.start) - Date.parse(a.start));
  for (const c of conns) {
    const m = c.metadata;
    const li = el("li", "conn");
    const host = (m.host || m.destinationIP) + ":" + m.destinationPort;
    const proc = m.processPath ? m.processPath.split("\\").pop() + " · " : "";
    const close = el("button", "icon", "×");
    close.title = t("conns.close");
    close.onclick = () => act(() => api("CloseConnection", c.id)).then(loadConns);
    li.append(
      el("span", "host", host),
      close,
      el("span", "meta", `${proc}${m.network} · ${(c.chains || []).slice().reverse().join(" → ")} · ↑${bytes(c.upload)} ↓${bytes(c.download)}`),
    );
    list.append(li);
  }
  $("conns-empty").hidden = conns.length > 0;
  $("close-all").hidden = conns.length === 0;
  $("conns-summary").textContent = conns.length
    ? `${t("conns.count")} · ${conns.length} · ${t("conns.total")} ↑${bytes(r.uploadTotal)} ↓${bytes(r.downloadTotal)}`
    : "";
}

$("close-all").onclick = () => act(() => api("CloseConnection", "")).then(loadConns);

// ---------- logs ----------

async function loadLogs() {
  const l = await act(() => api("Logs"));
  $("logs").textContent = l?.length ? l.join("\n") : t("logs.empty");
}
async function loadAppLogs() {
  const l = await act(() => api("AppLogs"));
  $("app-logs").textContent = l?.length ? l.join("\n") : "";
}
$("logs-refresh").onclick = () => { loadLogs(); loadAppLogs(); };
$("logs-file").onchange = async (ev) => {
  if (!(await act(() => api("SetLogFile", ev.target.checked)))) render(await api("Status"));
};

// ---------- start ----------

Events.On("status", (ev) => { render(ev.data); showNotice(); });

// the import form opens with "+ Add" (and is open while there is nothing yet)
function showImport(open) {
  $("import").hidden = !open;
  $("drop-hint").hidden = !open;
  if (open) $("import-input").focus();
}
$("import-toggle").onclick = () => showImport($("import").hidden);

// subscriptions from files: the button, or files dropped onto the window
function importToast(r, file) {
  let msg = `${r.name || t("subs.manual")}: ${t("toast.imported")} ${r.nodes}`;
  if (file) msg = `${file} → ${msg}`;
  toast(msg);
}
$("import-file").onclick = async () => {
  const r = await act(() => api("ImportSubscriptionFile"));
  if (r && r !== true) importToast(r);
};
Events.On("file-import", (ev) => {
  const e = ev.data;
  if (e.error) toast(`${e.file}: ${e.error}`, true);
  else importToast(e.result, e.file);
});
applyStatic();
resetTraffic();
api("Status").then(render).then(showNotice).catch((e) => toast(errText(e), true));
