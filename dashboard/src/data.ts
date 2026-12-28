export type GB = {
  ssrc: number | null;
  localAddr: string;
  remoteAddr: string;
  transport: string;
  multiplex: boolean;
  inboundRTPPackets: number;
  inboundRTPPacketsLost: number;
  inboundRTPPacketsInError: number;
  decodeErrors: number;
  queueDrops: number;
  inboundBytes: number;
  listener?: {
    routes: number;
    packets: number;
    unknownSSRC: number;
    queueDrops: number;
    filteredPackets: number;
    invalidPackets: number;
    bytes: number;
  };
};
export type Client = { type: string; id: string; gb28181?: GB };
export type Connection = Client & {
  state: "publish" | "read" | "forward";
  created: string;
  remoteAddr: string;
  entry: string;
  path: string;
  inboundBytes: number;
  outboundBytes: number;
  outboundFramesDiscarded: number;
  hevcMode: string;
  codecs: string[] | null;
  kickable: boolean;
  inRate?: number;
  outRate?: number;
};
export type ProtocolStats = {
  connections: Connection[];
  outputs: {
    type: string;
    entry: string;
    requests: number;
    active: number;
    outboundBytes: number;
    outboundFramesDiscarded: number;
  }[];
  operations: {
    action: string;
    success: number;
    failure: number;
    lastTime: string;
    lastSuccess: boolean;
  }[];
};
export function bitrate(rate?: number) {
  if (rate === undefined) return "—";
  const exp = rate >= 1e9 ? 3 : rate >= 1e6 ? 2 : rate >= 1e3 ? 1 : 0;
  return (
    (rate / 1000 ** exp).toFixed(exp ? 2 : 0) +
    " " +
    ["bps", "Kbps", "Mbps", "Gbps"][exp]
  );
}
export const entryName = (entry: string) =>
  ({ direct: "独立端口", cdn: "CDN", unified: "统一端口", dashboard: "预览" })[
    entry
  ] || entry;
export function loss(g: GB) {
  const total = g.inboundRTPPackets + g.inboundRTPPacketsLost;
  return total
    ? ((g.inboundRTPPacketsLost * 100) / total).toFixed(2) + "%"
    : "—";
}
export type Stream = {
  name: string;
  availableTime: string | null;
  inboundVideoFrames: number;
  fps?: number;
  inRate?: number;
  outRate?: number;
  available: boolean;
  online: boolean;
  onlineTime: string | null;
  readerCount: number;
  readers: Client[];
  source: Client | null;
  tracks2: {
    codec: string;
    codecProps?: { width?: number; height?: number } | null;
  }[];
  inboundBytes: number;
  outboundBytes: number;
  recording: boolean;
};
export type Point = {
  time: number;
  in: number;
  out: number;
  online: number;
  readers: number;
};
export type Status = {
  stats: ProtocolStats;
  version: string;
  started: string;
  heap: number;
  goroutines: number;
  cpu: number | null;
  endpoints: Record<string, string>;
  history: Point[];
  paths: Stream[] | null;
};
export const players = ["HTTP-FLV", "HTTP-fMP4", "WebRTC", "HLS"];
export const protocol = (value: string) =>
  (
    ({
      gb28181: "GB28181",
      httpFlv: "HTTP-FLV",
      httpFmp4: "HTTP-fMP4",
      webRTC: "WebRTC",
      moq: "MoQ",
      rpiCamera: "树莓派",
      redirect: "重定向",
    }) as Record<string, string>
  )[value.replace(/(Session|Conn|Source)$/, "")] ||
  value.replace(/(Session|Conn|Source)$/, "").toUpperCase();
export function codecs(s: Stream) {
  return (
    s.tracks2
      .map((t) =>
        t.codec === "MPEG-4 Audio" ? "AAC" : t.codec.replace(/^H26/, "H.26"),
      )
      .join(" · ") || "—"
  );
}
export function resolution(s: Stream) {
  const props = s.tracks2.find((t) => t.codecProps?.width)?.codecProps;
  return props?.width ? props.width + " × " + props.height : "";
}
export function duration(start: string | null, now: number) {
  if (!start) return "—";
  const secs = Math.max(0, Math.floor((now - Date.parse(start)) / 1000));
  return (
    (secs >= 86400 ? Math.floor(secs / 86400) + " 天 " : "") +
    [Math.floor(secs / 3600) % 24, Math.floor(secs / 60) % 60, secs % 60]
      .map((n) => String(n).padStart(2, "0"))
      .join(":")
  );
}
export function address(
  endpoints: Record<string, string>,
  type: string,
  path: string,
) {
  const base = endpoints[type].replace("{host}", location.hostname);
  if (type === "SRT") return base + "?streamid=read:" + path;
  const suffix: Record<string, string> = {
    "HTTP-FLV": ".flv",
    "HTTP-fMP4": ".mp4",
    HLS: "/index.m3u8",
    WebRTC: "/",
  };
  return base + "/" + path + (suffix[type] || "");
}
export function time(ms: number) {
  return new Date(ms).toLocaleTimeString("zh-CN", { hour12: false });
}
export function traffic(bytes: number) {
  const exponent = Math.min(
    4,
    Math.floor(Math.log(Math.max(1, bytes)) / Math.log(1024)),
  );
  return (
    (bytes / 1024 ** exponent).toFixed(exponent ? 1 : 0) +
    " " +
    ["B", "KB", "MB", "GB", "TB"][exponent]
  );
}

// A new connection or replacement stream starts a fresh counter series.
export function measureRates(prev: Status | undefined, cur: Status) {
  if (!prev || prev.started !== cur.started) return;
  const seconds =
    ((cur.history.at(-1)?.time ?? 0) - (prev.history.at(-1)?.time ?? 0)) / 1000;
  if (seconds < 0 || seconds > 10) return;
  const rate = (a: number, b: number) =>
    seconds > 0 && b >= a ? ((b - a) * 8) / seconds : undefined;
  const paths = new Map(prev.paths?.map((p) => [p.name, p]));
  for (const p of cur.paths || []) {
    const old = paths.get(p.name);
    if (!old || !p.availableTime || old.availableTime !== p.availableTime)
      continue;
    p.inRate = seconds ? rate(old.inboundBytes, p.inboundBytes) : old.inRate;
    p.outRate = seconds
      ? rate(old.outboundBytes, p.outboundBytes)
      : old.outRate;
    p.fps = seconds
      ? Math.max(0, p.inboundVideoFrames - old.inboundVideoFrames) / seconds
      : old.fps;
  }
  const connections = new Map(
    prev.stats.connections.map((c) => [c.type + "/" + c.id, c]),
  );
  for (const c of cur.stats.connections) {
    const old = connections.get(c.type + "/" + c.id);
    if (!old || old.created !== c.created) continue;
    c.inRate = seconds ? rate(old.inboundBytes, c.inboundBytes) : old.inRate;
    c.outRate = seconds
      ? rate(old.outboundBytes, c.outboundBytes)
      : old.outRate;
  }
}
