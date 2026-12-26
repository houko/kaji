// The texts of the page. Every language has the same keys. The states, placement and rollout texts follow the node*, placement* and cluster* keys of apps/kaji/locales. "reached" is said of a reading at or over its limit, "reopens" of one that is below it but not yet by enough.
export const words = {
  en: {
    title: "Kaji daemons", summary: (a, n) => `${a} of ${n} active`, updated: t => `Updated ${t}`, lost: "This daemon does not answer. Trying again…",
    control: "Control center ›", link: "Link or token from “kaji control link”", password: "Link or token from “kaji control link”, or this daemon’s password", signIn: "Show",
    denied: "Not accepted. The link may have expired or been revoked, and over a network the password alone may not be enough. Run “kaji control link” on the daemon’s computer for a new link.",
    active: "Active", draining: "Draining", updating: "Updating", failed: "Not answering", offline: "Offline", standby: "Starting", self: "this daemon",
    up: d => d && `up ${d}`, cpu: "CPU", memory: "Memory", limit: (v, l) => `${v} / ${l}`, load: v => `${v} of its limits`,
    runningSessions: "Running", sessions: "Sessions", workers: "Workers", terminals: "Terminals", scripts: "Scripts", queued: "Queued", disk: "Disk free", cores: "Cores",
    next: "Next automatic task goes here", ready: "Takes automatic tasks", blocked: "No automatic tasks",
    reasons: { off: "turned off", draining: "restarting", sessions: "session limit reached", cpu: "CPU limit reached", memory: "memory limit reached", disk: "too little disk space", taint: "only for tasks that tolerate its taints", outdated: "its daemon needs an update", no_answer: "no answer" },
    balancer: p => `Load balancer PID ${p}`, rollout: { running: "Replacing", waiting: "Waiting to replace", done: "Replaced", failed: "Could not replace" }, with: (s, a, b) => `${s} ${a} with ${b}`,
    hosts: "Computers", hostsActive: "Active", runningNow: "Sessions running", ofCapacity: n => `of ${n}`, needAttention: "Need attention", nextTask: "Next automatic task", nowhere: "No computer has room",
    limitLine: v => `Limit ${v}`, lastMinutes: n => `Last ${n} min`, collecting: "Collecting readings", noReading: "No reading", newWork: "Gets new work", daemons: "Daemons", limitsUsed: "Limits used",
    theme: "Appearance", themes: { auto: "Automatic", light: "Light", dark: "Dark" }, language: "Language", filterAll: "All", filterAttention: "Need attention", filterRunning: "Running sessions", search: "Find a computer", sort: "Order",
    sorts: { given: "As connected", load: "Most loaded", name: "Name" }, noMatch: "No computer matches", showAll: "Show all", pause: "Pause", resume: "Resume", paused: "Paused", loading: "Reading the computers…", retry: "Try again",
    reached: { cpu: (v, l) => `CPU ${v}, limit ${l}`, memory: (v, l) => `memory ${v}, limit ${l}`, sessions: (n, l) => `${n} of ${l} sessions`, disk: (v, l) => `${v} of disk free, needs ${l}`, taint: v => `only for tasks that tolerate ${v}` },
    reopens: { cpu: (v, l) => `CPU ${v}, resumes at ${l}`, memory: (v, l) => `memory ${v}, resumes at ${l}` },
    units: { day: n => `${n}d`, hour: n => `${n}h`, minute: n => `${n}m`, second: n => `${n}s` }, unitSpace: " ",
  },
  zh: {
    title: "Kaji 守护进程", summary: (a, n) => `${a}/${n} 运行中`, updated: t => `更新于 ${t}`, lost: "此守护进程没有响应，正在重试…",
    control: "控制中心 ›", link: "“kaji control link” 给出的链接或令牌", password: "“kaji control link” 给出的链接或令牌，或此守护进程的密码", signIn: "显示",
    denied: "未被接受。链接可能已过期或被撤销；通过网络访问时，仅有密码可能不够。请在守护进程所在的电脑上运行 “kaji control link” 获取新链接。",
    active: "运行中", draining: "排空中", updating: "更新中", failed: "没有响应", offline: "离线", standby: "启动中", self: "此守护进程",
    up: d => d && `已运行 ${d}`, cpu: "CPU", memory: "内存", limit: (v, l) => `${v} / ${l}`, load: v => `已用上限的 ${v}`,
    runningSessions: "运行中会话", sessions: "会话", workers: "工作进程", terminals: "终端", scripts: "脚本", queued: "排队中", disk: "磁盘可用", cores: "核心",
    next: "下一个自动任务在此运行", ready: "可接收自动任务", blocked: "不接收自动任务",
    reasons: { off: "已关闭", draining: "正在重启", sessions: "会话数已达上限", cpu: "CPU 已达上限", memory: "内存已达上限", disk: "磁盘空间不足", taint: "仅接收容忍其污点的任务", outdated: "守护进程需要更新", no_answer: "没有响应" },
    balancer: p => `负载均衡器 PID ${p}`, rollout: { running: "正在替换", waiting: "等待替换", done: "已替换", failed: "替换失败" }, with: (s, a, b) => `${s}：${a} → ${b}`,
    hosts: "电脑", hostsActive: "运行中", runningNow: "运行中的会话", ofCapacity: n => `/ ${n}`, needAttention: "需要关注", nextTask: "下一个自动任务", nowhere: "暂无空位",
    limitLine: v => `上限 ${v}`, lastMinutes: n => `最近 ${n} 分钟`, collecting: "正在收集数据", noReading: "暂无数据", newWork: "接收新工作", daemons: "守护进程", limitsUsed: "已用上限",
    theme: "外观", themes: { auto: "自动", light: "浅色", dark: "深色" }, language: "语言", filterAll: "全部", filterAttention: "需要关注", filterRunning: "有会话运行", search: "查找电脑", sort: "排序",
    sorts: { given: "连接顺序", load: "负载从高到低", name: "名称" }, noMatch: "没有匹配的电脑", showAll: "显示全部", pause: "暂停", resume: "继续", paused: "已暂停", loading: "正在读取电脑状态…", retry: "重试",
    reached: { cpu: (v, l) => `CPU ${v}，上限 ${l}`, memory: (v, l) => `内存 ${v}，上限 ${l}`, sessions: (n, l) => `会话 ${n}/${l}`, disk: (v, l) => `磁盘可用 ${v}，需要 ${l}`, taint: v => `仅接收容忍 ${v} 的任务` },
    reopens: { cpu: (v, l) => `CPU ${v}，降到 ${l} 后恢复`, memory: (v, l) => `内存 ${v}，降到 ${l} 后恢复` },
    units: { day: n => `${n}天`, hour: n => `${n}小时`, minute: n => `${n}分钟`, second: n => `${n}秒` }, unitSpace: "",
  },
  ja: {
    title: "Kaji デーモン", summary: (a, n) => `${n} 台中 ${a} 台が稼働中`, updated: t => `${t} に更新`, lost: "このデーモンが応答しません。再試行しています…",
    control: "コントロールセンター ›", link: "「kaji control link」のリンクかトークン", password: "「kaji control link」のリンクかトークン、またはこのデーモンのパスワード", signIn: "表示",
    denied: "受け付けられませんでした。リンクが期限切れか取り消された可能性があります。ネットワーク経由ではパスワードだけでは開けない場合があります。デーモンのコンピュータで「kaji control link」を実行し、新しいリンクを取得してください。",
    active: "稼働中", draining: "停止準備中", updating: "アップデート中", failed: "応答なし", offline: "オフライン", standby: "起動中", self: "このデーモン",
    up: d => d && `稼働 ${d}`, cpu: "CPU", memory: "メモリ", limit: (v, l) => `${v} / ${l}`, load: v => `上限の ${v}`,
    runningSessions: "実行中", sessions: "セッション", workers: "ワーカー", terminals: "ターミナル", scripts: "スクリプト", queued: "待機中", disk: "空き容量", cores: "コア",
    next: "次の自動タスクはここで実行", ready: "自動タスクを受け入れ中", blocked: "自動タスクなし",
    reasons: { off: "オフ", draining: "再起動中", sessions: "セッション数が上限に到達", cpu: "CPU が上限に到達", memory: "メモリが上限に到達", disk: "ディスクの空き不足", taint: "テイントを許容するタスクのみ", outdated: "デーモンの更新が必要", no_answer: "応答なし" },
    balancer: p => `ロードバランサー PID ${p}`, rollout: { running: "置き換え中", waiting: "置き換え待ち", done: "置き換え済み", failed: "置き換え失敗" }, with: (s, a, b) => `${s}：${a} → ${b}`,
    hosts: "コンピュータ", hostsActive: "稼働中", runningNow: "実行中のセッション", ofCapacity: n => `/ ${n}`, needAttention: "要確認", nextTask: "次の自動タスク", nowhere: "空きなし",
    limitLine: v => `上限 ${v}`, lastMinutes: n => `直近 ${n} 分`, collecting: "データを収集中", noReading: "データなし", newWork: "新規を担当", daemons: "デーモン", limitsUsed: "上限の使用率",
    theme: "外観", themes: { auto: "自動", light: "ライト", dark: "ダーク" }, language: "言語", filterAll: "すべて", filterAttention: "要確認", filterRunning: "セッション実行中", search: "コンピュータを検索", sort: "並び順",
    sorts: { given: "接続順", load: "負荷が高い順", name: "名前" }, noMatch: "一致するコンピュータがありません", showAll: "すべて表示", pause: "一時停止", resume: "再開", paused: "一時停止中", loading: "コンピュータを読み込み中…", retry: "再試行",
    reached: { cpu: (v, l) => `CPU ${v}、上限 ${l}`, memory: (v, l) => `メモリ ${v}、上限 ${l}`, sessions: (n, l) => `セッション ${n} / ${l}`, disk: (v, l) => `ディスクの空き ${v}、必要 ${l}`, taint: v => `${v} を許容するタスクのみ` },
    reopens: { cpu: (v, l) => `CPU ${v}、${l} まで下がると再開`, memory: (v, l) => `メモリ ${v}、${l} まで下がると再開` },
    units: { day: n => `${n}日`, hour: n => `${n}時間`, minute: n => `${n}分`, second: n => `${n}秒` }, unitSpace: "",
  },
};

export const languages = { en: "English", zh: "简体中文", ja: "日本語" };

// pickLanguage takes the saved choice, or else the first language of the browser that the page has.
export function pickLanguage(saved, preferred = []) {
  if (Object.hasOwn(words, saved)) return saved;
  return preferred.map(l => l.split("-")[0].toLowerCase()).find(l => Object.hasOwn(words, l)) || "en";
}
