// Append the HTTP response incrementally, with one outstanding append at a time.
// Network chunks can split MP4 boxes. The SourceBuffer parser reassembles them.
export function playFMP4(
  video: HTMLVideoElement,
  url: string,
  onError: (message: string) => void,
) {
  const controller = new AbortController();
  const { signal } = controller;
  const source = new MediaSource();
  const objectURL = URL.createObjectURL(source);
  function dispose() {
    if (signal.aborted) return;
    controller.abort();
    video.removeAttribute("src");
    video.load();
    URL.revokeObjectURL(objectURL);
  }
  function fail(message: string) {
    if (signal.aborted) return;
    dispose();
    onError(message);
  }
  async function pump() {
    const res = await fetch(url, { signal });
    if (!res.ok || !res.body) {
      fail(
        res.status === 401 || res.status === 403
          ? "没有读取权限"
          : "直播流不可用",
      );
      return;
    }
    const mime = res.headers.get("Content-Type");
    if (!mime || !MediaSource.isTypeSupported(mime)) {
      fail("浏览器不支持该音视频编码，请切换协议");
      return;
    }
    const buffer = source.addSourceBuffer(mime);
    buffer.addEventListener("error", () => fail("fMP4 解码失败，请检查编码"), {
      signal,
    });
    const reader = res.body.getReader();
    const updated = () =>
      new Promise<void>((resolve) => {
        buffer.addEventListener("updateend", () => resolve(), {
          once: true,
          signal,
        });
      });
    while (!signal.aborted) {
      const { done, value } = await reader.read();
      if (done) {
        fail("直播流已中断");
        return;
      }
      buffer.appendBuffer(value);
      await updated();
      const ranges = video.buffered;
      if (!ranges.length) continue;
      const last = ranges.length - 1;
      const end = ranges.end(last);
      if (!video.paused && end - video.currentTime > 3) {
        video.currentTime = Math.max(ranges.start(last), end - 0.5);
      } else if (video.currentTime < ranges.start(0)) {
        video.currentTime = ranges.start(0);
      }
      // Bound memory even if the user leaves a preview paused.
      if (end - ranges.start(0) > 30) {
        buffer.remove(0, end - 15);
        await updated();
      }
    }
  }
  video.addEventListener(
    "error",
    () => fail("fMP4 播放失败，请重试或切换协议"),
    { signal },
  );
  source.addEventListener(
    "sourceopen",
    () => {
      void pump().catch(() => fail("无法播放，请重试或切换协议"));
    },
    { once: true, signal },
  );
  video.src = objectURL;
  return dispose;
}
