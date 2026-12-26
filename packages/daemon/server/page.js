"use strict";
// The part of the control page that knows no session: words, sign-in and polling. The status page signs in with the same tokens (fleetui/storage.js).
const common = {
  en: {
    updated: t => `Updated ${t}`, lost: "This daemon does not answer. Trying again…", old: t => `Shown is what was known at ${t}.`,
    link: "Link or token from “kaji control link”",
    password: "Link or token from “kaji control link”, or this daemon’s password", signIn: "Show", denied: "Not accepted. The link may have expired or been revoked, and over a network the password alone may not be enough. Run “kaji control link” on the daemon’s computer for a new link.",
  },
  zh: {
    updated: t => `更新于 ${t}`, lost: "此守护进程没有响应，正在重试…", old: t => `显示的是 ${t} 的状态。`,
    link: "“kaji control link” 给出的链接或令牌",
    password: "“kaji control link” 给出的链接或令牌，或此守护进程的密码", signIn: "显示", denied: "未被接受。链接可能已过期或被撤销；通过网络访问时，仅有密码可能不够。请在守护进程所在的电脑上运行 “kaji control link” 获取新链接。",
  },
  ja: {
    updated: t => `${t} に更新`, lost: "このデーモンが応答しません。再試行しています…", old: t => `${t} 時点の状態を表示しています。`,
    link: "「kaji control link」のリンクかトークン",
    password: "「kaji control link」のリンクかトークン、またはこのデーモンのパスワード", signIn: "表示", denied: "受け付けられませんでした。リンクが期限切れか取り消された可能性があります。ネットワーク経由ではパスワードだけでは開けない場合があります。デーモンのコンピュータで「kaji control link」を実行し、新しいリンクを取得してください。",
  },
};
const $ = id => document.getElementById(id);
function start(words) {
  const lang = navigator.languages.map(l => l.slice(0, 2)).find(l => words[l]) || "en";
  const t = { ...common[lang], ...words[lang] };
  document.documentElement.lang = lang;
  document.title = $("title").textContent = t.title;
  $("login-label").textContent = t.password;
  $("login-go").textContent = t.signIn;
  $("other").textContent = t.other;
  return t;
}

// Everything a daemon reports goes in as text, never as markup.
function el(tag, cls, ...children) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...children.filter(c => c !== null && c !== undefined && c !== "" && c !== false));
  return e;
}

// A link's token can only read these pages and stays until it expires, so that a bookmark works. A password can do anything and goes with the tab.
const linkKey = "kaji-web-token", passwordKey = "kaji-status-password", fragment = "#token=";
const credential = () => localStorage.getItem(linkKey) || sessionStorage.getItem(passwordKey) || "";
function forget() {
  localStorage.removeItem(linkKey);
  sessionStorage.removeItem(passwordKey);
}
const tokenIn = value => value.slice(value.indexOf(fragment) < 0 ? 0 : value.indexOf(fragment) + fragment.length).trim();
function remember(value) {
  if (!value) return;
  forget();
  if (value.startsWith("kji_web_")) localStorage.setItem(linkKey, value);
  else sessionStorage.setItem(passwordKey, value);
}
function takeFragment() {
  if (!location.hash.startsWith(fragment)) return;
  remember(tokenIn(location.hash));
  // The token must not stay in the address bar, the history or a shared address.
  history.replaceState(null, "", location.pathname + location.search);
}

// poll shows the data at url while the page is visible. show gets each new answer, and clear is called when the reader has to sign in.
function poll(url, show, clear) {
  let timer = 0, busy = false, last = "", readAt = "", linkOnly = false;
  const words = common[document.documentElement.lang];
  const load = token => fetch(url, { headers: token ? { Authorization: "Bearer " + token } : {}, signal: AbortSignal.timeout(20000) });
  // What was read before the connection broke stays readable, but without the colours that say how things are now.
  const stale = on => document.body.classList.toggle("stale", on);
  async function refresh() {
    clearTimeout(timer);
    if (busy || document.hidden) return;
    busy = true;
    let again = true;
    try {
      const token = credential();
      let resp = await load(token);
      if (resp.status === 401 && token) {
        // Without a token the page may still be open to this computer.
        forget();
        resp = await load("");
      }
      if (resp.status === 401) {
        again = false;
        last = readAt = "";
        stale(false);
        linkOnly = resp.headers.get("Kaji-Sign-In") === "link";
        $("login-label").textContent = linkOnly ? words.link : words.password;
        $("login-error").textContent = token ? words.denied : "";
        $("login").hidden = false;
        $("summary").textContent = $("note").textContent = "";
        clear();
        return;
      }
      if (!resp.ok && resp.status !== 409) throw new Error(resp.statusText);
      const body = await resp.text();
      $("login").hidden = true;
      if (body !== last) show(resp.ok ? JSON.parse(body) : null);
      last = body;
      readAt = new Date().toLocaleTimeString();
      stale(false);
      $("note").textContent = words.updated(readAt);
    } catch (err) {
      console.error(err);
      stale(true);
      $("note").textContent = readAt ? `${words.lost} ${words.old(readAt)}` : words.lost;
    } finally {
      busy = false;
      if (again) timer = setTimeout(refresh, 5000);
    }
  }
  $("login").addEventListener("submit", e => {
    e.preventDefault();
    const value = tokenIn($("password").value);
    $("password").value = "";
    // A password that is not accepted here must not cross the network.
    if (linkOnly && !/^kji_(web|dev)_/.test(value)) {
      $("login-error").textContent = words.denied;
      return;
    }
    remember(value);
    refresh();
  });
  document.addEventListener("visibilitychange", refresh);
  addEventListener("hashchange", () => { takeFragment(); refresh(); });
  takeFragment();
  refresh();
}
