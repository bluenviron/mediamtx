<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { RefreshCw, Link2, VideoOff } from "@lucide/vue";
import { playFMP4 } from "./fmp4";
import { players, type Stream } from "./data";
const props = defineProps<{
  stream: Stream;
  endpoints: Record<string, string>;
}>();
defineEmits<{ links: [] }>();
const options = computed(() =>
  players.filter((p) => {
    if (!props.endpoints[p]) return false;
    const has = (codec: string) =>
      props.stream.tracks2.some((t) => t.codec === codec);
    if (p === "HTTP-FLV" || p === "HTTP-fMP4")
      return has("H264") || has("H265") || has("MPEG-4 Audio");
    return true;
  }),
);
const selected = ref("");
const method = computed(() =>
  options.value.includes(selected.value) ? selected.value : options.value[0],
);
const video = ref<HTMLVideoElement>();
const error = ref("");
const retry = ref(0);
const direct = computed(
  () => method.value === "HTTP-FLV" || method.value === "HTTP-fMP4",
);
const src = computed(() => {
  const name = props.stream.name;
  if (method.value === "HTTP-FLV") return "/media/flv/" + name + ".flv";
  if (method.value === "HTTP-fMP4") return "/media/fmp4/" + name + ".mp4";
  return "/media/" + method.value?.toLowerCase() + "/" + name + "/";
});
watch(
  [video, src, retry],
  async ([element, url], _, cleanup) => {
    error.value = "";
    if (!element) return;
    if (method.value === "HTTP-fMP4") {
      if (!window.MediaSource) {
        error.value = "当前浏览器不支持 MSE，请切换协议";
        return;
      }
      cleanup(
        playFMP4(element, url, (message) => {
          error.value = message;
        }),
      );
      return;
    }
    if (method.value !== "HTTP-FLV") return;
    let stopped = false;
    let dispose = () => {};
    cleanup(() => {
      stopped = true;
      dispose();
    });
    try {
      const { default: flv } = await import("mpegts.js");
      if (stopped) return;
      if (!flv.isSupported()) {
        error.value = "当前浏览器不支持 FLV 播放，请切换协议";
        return;
      }
      const avc = props.stream.tracks2.some((t) => t.codec === "H264");
      const hevc = props.stream.tracks2.some((t) => t.codec === "H265");
      if (hevc && !avc && !flv.getFeatureList().mseH265Playback) {
        error.value =
          "当前浏览器不支持 HEVC 播放，请使用支持 H.265 的设备或切换到 H.264 视频源";
        return;
      }
      const player = flv.createPlayer(
        {
          type: "flv",
          isLive: true,
          url,
          hasVideo: avc || hevc,
          hasAudio: props.stream.tracks2.some(
            (t) => t.codec === "MPEG-4 Audio",
          ),
        },
        { enableStashBuffer: false, liveBufferLatencyChasing: true },
      );
      dispose = () => player.destroy();
      player.on(flv.Events.ERROR, () => {
        if (!stopped) error.value = "播放失败，请检查读取权限及流编码";
      });
      player.attachMediaElement(element);
      player.load();
      await element.play();
    } catch {
      if (!stopped) error.value = "无法播放，请重试或切换协议";
    }
  },
  { flush: "post" },
);
</script>
<template>
  <article class="player panel">
    <div class="screen">
      <template v-if="method && stream.available">
        <video
          v-if="direct"
          :key="src"
          ref="video"
          muted
          autoplay
          playsinline
          controls
        ></video>
        <iframe
          v-else
          :key="src"
          :src="src"
          allow="autoplay; fullscreen; picture-in-picture"
          :title="stream.name"
        ></iframe>
        <div v-if="error" class="play-error">
          {{ error }}
          <button @click="retry++"><RefreshCw :size="15" />重试</button>
        </div>
      </template>
      <div v-else class="play-error">
        <VideoOff />{{
          stream.available ? "没有可用的浏览器播放协议" : "直播流已离线"
        }}
      </div>
    </div>
    <footer class="flex items-center gap-3">
      <strong class="truncate flex-1">{{ stream.name }}</strong>
      <select
        v-if="method"
        aria-label="播放协议"
        :value="method"
        @change="selected = ($event.target as HTMLSelectElement).value"
      >
        <option v-for="p in options" :key="p">{{ p }}</option>
      </select>
      <button class="icon" aria-label="播放地址" @click="$emit('links')">
        <Link2 :size="18" />
      </button>
    </footer>
  </article>
</template>
