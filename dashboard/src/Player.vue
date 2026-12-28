<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { RefreshCw, Link2, VideoOff } from "@lucide/vue";
import { players, type Stream } from "./data";
const props = defineProps<{
  stream: Stream;
  endpoints: Record<string, string>;
}>();
defineEmits<{ links: [] }>();
const options = computed(() =>
  players.filter(
    (p) =>
      props.endpoints[p] &&
      (p !== "HTTP-FLV" ||
        props.stream.tracks2.some((t) =>
          ["H264", "MPEG-4 Audio"].includes(t.codec),
        )),
  ),
);
const selected = ref("");
const method = computed(() =>
  options.value.includes(selected.value) ? selected.value : options.value[0],
);
const video = ref<HTMLVideoElement>();
const error = ref("");
const retry = ref(0);
const src = computed(
  () =>
    "/media/" +
    (method.value === "HTTP-FLV" ? "flv" : method.value?.toLowerCase()) +
    "/" +
    props.stream.name +
    (method.value === "HTTP-FLV" ? ".flv" : "/"),
);
watch(
  [video, src, retry],
  async ([element, url], _, cleanup) => {
    error.value = "";
    if (!element || method.value !== "HTTP-FLV") return;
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
      const player = flv.createPlayer(
        {
          type: "flv",
          isLive: true,
          url,
          hasVideo: props.stream.tracks2.some((t) => t.codec === "H264"),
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
          v-if="method === 'HTTP-FLV'"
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
