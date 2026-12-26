// The texts of the page. Every language has the same keys.
export const words = {
  en: {
    title: "Kaji daemons", summary: (a, n) => `${a} of ${n} active`, updated: t => `Updated ${t}`, lost: "This daemon does not answer. Trying again…",
    password: "Password of this daemon", signIn: "Show", denied: "Not accepted. From another computer on the tailnet, open this page through SSH instead.",
    active: "Active", draining: "Draining", updating: "Updating", failed: "Not answering", offline: "Offline", standby: "Starting", self: "this daemon",
    up: d => `up ${d}`, cpu: "CPU", memory: "Memory", limit: (v, l) => `${v} / ${l}`, load: v => `${v} of its limits used`,
    runningSessions: "Running", sessions: "Sessions", workers: "Workers", terminals: "Terminals", scripts: "Scripts", queued: "Queued", disk: "Disk free", cores: "Cores",
    next: "Gets the next automatic task", ready: "Takes automatic tasks", blocked: "No automatic tasks",
    reasons: { off: "turned off", draining: "about to restart", sessions: "as many sessions run as allowed", cpu: "CPU over its limit", memory: "memory over its limit", disk: "disk nearly full", outdated: "its Kaji is too old", no_answer: "no answer" },
    balancer: p => `Load balancer PID ${p}`, rollout: { running: "Replacing", waiting: "Waiting to replace", done: "Replaced", failed: "Could not replace" }, with: (s, a, b) => `${s} v${a} with v${b}`,
    hosts: "Computers", hostsActive: "Active", runningNow: "Sessions running", ofCapacity: n => `of ${n}`, needAttention: "Need attention", nextTask: "Next automatic task", nowhere: "No computer has room",
    limitLine: v => `Limit ${v}`, lastMinutes: n => `Last ${n} min`, collecting: "Collecting readings", noReading: "No reading", newWork: "Gets new work", daemons: "Daemons", limitsUsed: "Limits used",
    theme: "Appearance", themes: { auto: "Automatic", light: "Light", dark: "Dark" }, language: "Language", filterAll: "All", filterAttention: "Need attention", filterRunning: "Running sessions", search: "Find a computer", sort: "Order",
    sorts: { given: "As connected", load: "Most loaded", name: "Name" }, noMatch: "No computer matches", showAll: "Show all", pause: "Pause", resume: "Resume", paused: "Paused", loading: "Reading the computers…", retry: "Try again",
  },
  zh: {
    title: "Kaji 守护进程", summary: (a, n) => `${n} 个中 ${a} 个活动`, updated: t => `更新于 ${t}`, lost: "此守护进程没有响应，正在重试…",
    password: "此守护进程的密码", signIn: "显示", denied: "未被接受。若从 tailnet 上的其他电脑访问，请改用 SSH 打开此页面。",
    active: "活动", draining: "正在排空", updating: "正在更新", failed: "没有响应", offline: "离线", standby: "正在启动", self: "本守护进程",
    up: d => `已运行 ${d}`, cpu: "CPU", memory: "内存", limit: (v, l) => `${v} / ${l}`, load: v => `已用上限的 ${v}`,
    runningSessions: "运行中", sessions: "会话", workers: "工作进程", terminals: "终端", scripts: "脚本", queued: "排队中", disk: "磁盘可用", cores: "核心",
    next: "下一个自动任务在此运行", ready: "接收自动任务", blocked: "不接收自动任务",
    reasons: { off: "已关闭", draining: "即将重启", sessions: "运行中的会话已达上限", cpu: "CPU 超过上限", memory: "内存超过上限", disk: "磁盘空间不足", outdated: "Kaji 版本过旧", no_answer: "没有响应" },
    balancer: p => `负载均衡器 PID ${p}`, rollout: { running: "正在替换", waiting: "等待替换", done: "已替换", failed: "替换失败" }, with: (s, a, b) => `${s}：v${a} → v${b}`,
    hosts: "电脑", hostsActive: "活动", runningNow: "运行中的会话", ofCapacity: n => `/ ${n}`, needAttention: "需要关注", nextTask: "下一个自动任务", nowhere: "没有电脑有空位",
    limitLine: v => `上限 ${v}`, lastMinutes: n => `最近 ${n} 分钟`, collecting: "正在收集读数", noReading: "没有读数", newWork: "接收新工作", daemons: "守护进程", limitsUsed: "已用上限",
    theme: "外观", themes: { auto: "自动", light: "浅色", dark: "深色" }, language: "语言", filterAll: "全部", filterAttention: "需要关注", filterRunning: "有会话运行", search: "查找电脑", sort: "排序",
    sorts: { given: "连接顺序", load: "负载最高", name: "名称" }, noMatch: "没有匹配的电脑", showAll: "显示全部", pause: "暂停", resume: "继续", paused: "已暂停", loading: "正在读取各电脑…", retry: "重试",
  },
  ja: {
    title: "Kaji デーモン", summary: (a, n) => `${n} 件中 ${a} 件が稼働中`, updated: t => `${t} に更新`, lost: "このデーモンが応答しません。再試行しています…",
    password: "このデーモンのパスワード", signIn: "表示", denied: "受け付けられませんでした。tailnet の別のコンピュータからは、SSH 経由でこのページを開いてください。",
    active: "稼働中", draining: "ドレイン中", updating: "更新中", failed: "応答なし", offline: "オフライン", standby: "起動中", self: "このデーモン",
    up: d => `稼働 ${d}`, cpu: "CPU", memory: "メモリ", limit: (v, l) => `${v} / ${l}`, load: v => `上限の ${v} を使用`,
    runningSessions: "実行中", sessions: "セッション", workers: "ワーカー", terminals: "ターミナル", scripts: "スクリプト", queued: "待機中", disk: "ディスク空き", cores: "コア",
    next: "次の自動タスクはここで実行", ready: "自動タスクを受け入れ", blocked: "自動タスクなし",
    reasons: { off: "オフ", draining: "まもなく再起動", sessions: "実行中のセッションが上限", cpu: "CPU が上限超過", memory: "メモリが上限超過", disk: "ディスクの空き不足", outdated: "Kaji が古すぎます", no_answer: "応答なし" },
    balancer: p => `ロードバランサー PID ${p}`, rollout: { running: "置き換え中", waiting: "置き換え待ち", done: "置き換え済み", failed: "置き換え失敗" }, with: (s, a, b) => `${s}：v${a} → v${b}`,
    hosts: "コンピュータ", hostsActive: "稼働中", runningNow: "実行中のセッション", ofCapacity: n => `/ ${n}`, needAttention: "要確認", nextTask: "次の自動タスク", nowhere: "空きのあるコンピュータなし",
    limitLine: v => `上限 ${v}`, lastMinutes: n => `直近 ${n} 分`, collecting: "計測値を収集中", noReading: "計測値なし", newWork: "新しい作業を受け取る", daemons: "デーモン", limitsUsed: "上限の使用率",
    theme: "外観", themes: { auto: "自動", light: "ライト", dark: "ダーク" }, language: "言語", filterAll: "すべて", filterAttention: "要確認", filterRunning: "セッション実行中", search: "コンピュータを検索", sort: "並び順",
    sorts: { given: "接続順", load: "負荷が高い順", name: "名前" }, noMatch: "一致するコンピュータがありません", showAll: "すべて表示", pause: "一時停止", resume: "再開", paused: "一時停止中", loading: "コンピュータを読み込み中…", retry: "再試行",
  },
};

export const languages = { en: "English", zh: "简体中文", ja: "日本語" };

// pickLanguage takes the saved choice, or else the first language of the browser that the page has.
export function pickLanguage(saved, preferred = []) {
  if (Object.hasOwn(words, saved)) return saved;
  return preferred.map(l => l.slice(0, 2).toLowerCase()).find(l => Object.hasOwn(words, l)) || "en";
}
