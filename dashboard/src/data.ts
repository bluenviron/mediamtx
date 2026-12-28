export type Client = { type: string; id: string };
export type Stream = {
  name: string;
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
