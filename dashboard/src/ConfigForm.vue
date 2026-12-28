<script setup lang="ts">
import { computed, ref } from "vue";
import {
  SlidersHorizontal,
  Radio,
  TowerControl,
  HardDrive,
  ShieldCheck,
  Plus,
  Trash2,
} from "@lucide/vue";
import { isMap, isSeq, isScalar, parseDocument } from "yaml";
const props = defineProps<{ text: string; readonly: boolean }>();
const emit = defineEmits<{ edit: [string]; yaml: []; error: [string] }>();
const groups = [
  {
    title: "基础设置",
    icon: SlidersHorizontal,
    color: "#1682fe",
    desc: "日志、连接与数据缓冲",
  },
  {
    title: "协议设置",
    icon: Radio,
    color: "#7865e9",
    desc: "服务开关与监听地址",
  },
  {
    title: "直播流",
    icon: TowerControl,
    color: "#11a983",
    desc: "管理流路径和拉流来源",
  },
  {
    title: "录制",
    icon: HardDrive,
    color: "#f19a26",
    desc: "所有路径的默认录制策略",
  },
  {
    title: "鉴权",
    icon: ShieldCheck,
    color: "#db5378",
    desc: "认证方式和内部用户",
  },
];
const selected = ref(0);
const group = computed(() => groups[selected.value]);
const doc = computed(() => parseDocument(props.text, { uniqueKeys: true }));
const paths = computed(() => {
  const node = doc.value.get("paths", true);
  return isMap(node) ? node.items.map((item) => String(item.key)) : [];
});
const path = ref("");
const current = computed(() =>
  paths.value.includes(path.value) ? path.value : paths.value[0],
);
const newPath = ref("");
const users = computed(() => {
  const node = doc.value.get("authInternalUsers", true);
  return isSeq(node)
    ? (node.toJSON() as { user?: string; permissions?: { action: string }[] }[])
    : [];
});
type Field = {
  key: string;
  label: string;
  initial: string | boolean | number;
  options?: string[];
  labels?: Record<string, string>;
  address?: string;
};
function listener(key: string, label: string, address: string): Field {
  return { key, label, address, initial: !key.startsWith("http") };
}
function hevcMode(
  key: string,
  label: string,
  initial: "auto" | "legacy",
): Field {
  return {
    key,
    label,
    initial,
    options:
      initial === "auto"
        ? ["auto", "legacy", "enhanced"]
        : ["legacy", "enhanced"],
    labels: {
      auto: "自动协商",
      legacy: "传统 · CodecID 12",
      enhanced: "增强 · hvc1",
    },
  };
}
const protocols: Field[] = [
  listener("httpLive", "统一 HTTP 入口", "127.0.0.1:8082"),
  listener("httpFLV", "HTTP-FLV", ":8080"),
  hevcMode("httpFLVHEVCMode", "HTTP-FLV HEVC 封装", "legacy"),
  listener("httpFMP4", "HTTP-fMP4", ":8081"),
  listener("hls", "HLS", ":8888"),
  listener("webrtc", "WebRTC", ":8889"),
  listener("rtsp", "RTSP", ":8554"),
  listener("rtmp", "RTMP", ":1935"),
  hevcMode("rtmpHEVCMode", "RTMP HEVC 封装", "auto"),
  listener("srt", "SRT", ":8890"),
];
const fields = computed<Field[]>(() => {
  switch (selected.value) {
    case 0:
      return [
        {
          key: "logLevel",
          label: "日志级别",
          initial: "info",
          options: ["debug", "info", "warn", "error"],
        },
        { key: "readTimeout", label: "读取超时", initial: "10s" },
        { key: "writeTimeout", label: "写入超时", initial: "10s" },
        { key: "writeQueueSize", label: "写入队列大小", initial: 512 },
        { key: "api", label: "Control API", initial: false, address: ":9997" },
        {
          key: "metrics",
          label: "Prometheus 指标",
          initial: false,
          address: ":9998",
        },
      ];
    case 1:
      return protocols;
    case 2:
      return current.value
        ? [
            {
              key: "source",
              label: "流来源",
              initial: String(
                doc.value.getIn(["pathDefaults", "source"]) ?? "publisher",
              ),
            },
            {
              key: "sourceOnDemand",
              label: "按需拉流",
              initial: inheritedBoolean("sourceOnDemand"),
            },
            {
              key: "maxReaders",
              label: "最大读者数",
              initial: Number(
                doc.value.getIn(["pathDefaults", "maxReaders"]) ?? 0,
              ),
            },
            {
              key: "record",
              label: "录制此路径",
              initial: inheritedBoolean("record"),
            },
          ]
        : [];
    case 3:
      return [
        { key: "record", label: "自动录制", initial: false },
        {
          key: "recordPath",
          label: "存储路径",
          initial: "./recordings/%path/%Y-%m-%d_%H-%M-%S-%f_%z",
        },
        {
          key: "recordFormat",
          label: "文件格式",
          initial: "fmp4",
          options: ["fmp4", "mpegts"],
        },
        { key: "recordPartDuration", label: "分片时长", initial: "1s" },
        { key: "recordSegmentDuration", label: "文件时长", initial: "1h" },
        { key: "recordDeleteAfter", label: "保留时长", initial: "1d" },
      ];
    default:
      return [
        {
          key: "authMethod",
          label: "认证方式",
          initial: "internal",
          options: ["internal", "http", "jwt"],
        },
        { key: "authHTTPAddress", label: "HTTP 认证地址", initial: "" },
        { key: "authJWTJWKS", label: "JWT 公钥地址", initial: "" },
        {
          key: "authJWTClaimKey",
          label: "权限声明字段",
          initial: "mediamtx_permissions",
        },
      ];
  }
});
function keys(key: string) {
  if (selected.value === 2) return ["paths", current.value, key];
  if (selected.value === 3) return ["pathDefaults", key];
  return [key];
}
function inheritedBoolean(key: string) {
  const v = doc.value.getIn(["pathDefaults", key]);
  return v === true || (typeof v === "string" && /^(yes|true|on)$/i.test(v));
}
function value(key: string, fallback: unknown) {
  const v = doc.value.getIn(keys(key)) ?? fallback;
  if (typeof fallback === "boolean" && typeof v === "string")
    return /^(yes|true|on)$/i.test(v);
  return v;
}
function set(parts: string[], v: unknown, remove = false) {
  if (props.readonly) return;
  try {
    const parsed = parseDocument(props.text);
    const node = parsed.getIn(parts, true);
    // Keep the original tokens around a single changed value, including inline comments.
    if (
      !remove &&
      isScalar(node) &&
      node.range &&
      node.range[0] !== node.range[1] &&
      v !== null
    ) {
      const [a, b] = node.range;
      emit(
        "edit",
        props.text.slice(0, a) + JSON.stringify(v) + props.text.slice(b),
      );
      return;
    }
    if (remove) parsed.deleteIn(parts);
    else {
      for (let i = 1; i < parts.length; i++) {
        const parent = parts.slice(0, i);
        if (parsed.getIn(parent) == null)
          parsed.setIn(parent, parsed.createNode({}));
      }
      parsed.setIn(parts, v);
    }
    emit("edit", parsed.toString({ lineWidth: 0 }));
  } catch {
    emit("error", "无法修改此字段，请在 YAML 中检查层级和类型");
  }
}
function change(key: string, e: Event, numeric = false) {
  const input = e.target as HTMLInputElement;
  set(
    keys(key),
    numeric && input.value !== "" ? Number(input.value) : input.value,
  );
}
function add() {
  const name = newPath.value.trim();
  if (!name || paths.value.includes(name)) return;
  set(["paths", name], {});
  path.value = name;
  newPath.value = "";
}
</script>
<template>
  <div v-if="doc.errors.length" class="bad">
    请先在 YAML 中修复语法错误。<button @click="emit('yaml')">
      打开编辑器
    </button>
  </div>
  <div v-else class="form-grid">
    <div class="categories">
      <button
        v-for="(g, i) in groups"
        :key="g.title"
        :aria-pressed="i === selected"
        @click="selected = i"
      >
        <span :style="{ background: g.color }"
          ><component :is="g.icon" :size="17" /></span
        >{{ g.title }}
      </button>
    </div>
    <div class="properties">
      <h2>{{ group.title }}</h2>
      <p>{{ group.desc }}</p>
      <div v-if="selected === 2" class="paths">
        <select
          v-if="paths.length"
          aria-label="当前路径"
          :value="current"
          @change="path = ($event.target as HTMLSelectElement).value"
        >
          <option v-for="p in paths" :key="p">{{ p }}</option>
        </select>
        <button
          v-if="current && !readonly"
          aria-label="删除路径"
          @click="set(['paths', current], null, true)"
        >
          <Trash2 :size="16" />
        </button>
        <template v-if="!readonly"
          ><input
            v-model="newPath"
            placeholder="新路径，如 live/main"
            @keyup.enter="add"
          /><button
            :disabled="!newPath.trim() || paths.includes(newPath.trim())"
            @click="add"
          >
            <Plus :size="16" />添加
          </button></template
        >
        <span v-if="!paths.length && readonly">尚未定义路径</span>
      </div>
      <div class="prop" v-for="f in fields" :key="f.key">
        <div>
          <strong>{{ f.label }}</strong
          ><small>{{ f.key }}</small>
        </div>
        <div class="controls">
          <input
            v-if="f.address"
            :disabled="readonly"
            :aria-label="f.label + ' 监听地址'"
            :value="value(f.key + 'Address', f.address)"
            @change="change(f.key + 'Address', $event)"
          />
          <button
            v-if="typeof f.initial === 'boolean'"
            class="switch"
            role="switch"
            :aria-label="f.label"
            :aria-checked="!!value(f.key, f.initial)"
            :disabled="readonly"
            @click="set(keys(f.key), !value(f.key, f.initial))"
          ></button>
          <select
            v-else-if="f.options"
            :aria-label="f.label"
            :disabled="readonly"
            :value="value(f.key, f.initial)"
            @change="change(f.key, $event)"
          >
            <option v-for="o in f.options" :key="o" :value="o">
              {{ f.labels?.[o] ?? o }}
            </option>
          </select>
          <input
            v-else
            :aria-label="f.label"
            :disabled="readonly"
            :type="typeof f.initial === 'number' ? 'number' : 'text'"
            :value="value(f.key, f.initial)"
            @change="change(f.key, $event, typeof f.initial === 'number')"
          />
        </div>
      </div>
      <template v-if="selected === 4">
        <div v-for="(u, i) in users" :key="i" class="prop">
          <strong>{{ u?.user }}</strong
          ><span>{{
            u?.permissions?.map?.((p) => p?.action).join(" · ")
          }}</span>
        </div>
        <button class="more" @click="emit('yaml')">
          在 YAML 中查看用户和权限 →
        </button>
      </template>
    </div>
  </div>
</template>
<style scoped>
.form-grid {
  display: grid;
  grid-template-columns: clamp(180px, 19vw, 250px) minmax(0, 1fr);
  min-height: 450px;
}
.categories {
  border-right: 1px solid var(--line);
  padding: 20px 14px;
}
.categories button {
  display: flex;
  width: 100%;
  padding: 11px 13px;
  gap: 12px;
  border-radius: 12px;
  color: var(--text);
  font-weight: 500;
  white-space: nowrap;
}
.categories button:hover {
  background: var(--inset);
}
.categories button[aria-pressed="true"] {
  color: var(--accent);
  background: color-mix(in srgb, var(--accent) 10%, transparent);
  font-weight: 600;
}
.categories span {
  display: grid;
  place-items: center;
  color: white;
  border-radius: 7px;
  width: 27px;
  height: 27px;
  box-shadow: inset 0 1px 2px #ffffff50;
}
.properties {
  padding: 26px clamp(18px, 3vw, 46px) 18px;
  min-width: 0;
}
h2 {
  font-size: 20px;
  font-weight: 650;
  letter-spacing: -0.4px;
}
p,
small {
  display: block;
  color: var(--muted);
  font-size: 13px;
  margin: 3px 0 16px;
}
small {
  font:
    12px/1.4 ui-monospace,
    monospace;
  margin: 3px 0 0;
}
.prop,
.paths,
.controls {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}
.prop {
  justify-content: space-between;
  border-top: 1px solid var(--line);
  padding: 15px 0;
  overflow-wrap: anywhere;
}
strong {
  font-weight: 550;
}
.prop span {
  font-size: 13px;
  color: var(--muted);
  text-align: right;
}
.controls {
  flex: 1;
  justify-content: flex-end;
  max-width: 60%;
}
input,
select {
  width: min(100%, 280px);
  min-width: 0;
  background: var(--inset);
  border: 1px solid var(--line);
  border-radius: 10px;
  color: var(--text);
  padding: 8px 12px;
  font-size: 13px;
}
input:disabled,
select:disabled {
  opacity: 1;
}
select {
  width: min(100%, 164px);
}
.switch {
  width: 42px;
  height: 25px;
  padding: 3px;
  background: #9298a966;
  border-radius: 18px;
  flex: none;
  justify-content: start;
  transition: background 0.2s;
}
.switch[aria-checked="true"] {
  background: #2dc86d;
}
.switch:after {
  content: "";
  width: 19px;
  height: 19px;
  border-radius: 50%;
  background: white;
  box-shadow: 0 1px 4px #0003;
  transition: transform 0.2s;
}
.switch[aria-checked="true"]:after {
  transform: translateX(17px);
}
.paths {
  margin-bottom: 18px;
  flex-wrap: wrap;
}
.paths input {
  flex: 1;
  min-width: 140px;
}
.paths button,
.more,
.bad button {
  gap: 5px;
  color: var(--accent);
}
.bad {
  padding: 30px;
}
@media (max-width: 900px) {
  .form-grid {
    display: block;
    min-height: 0;
  }
  .categories {
    display: flex;
    gap: 6px;
    overflow: auto;
    border: 0;
    border-bottom: 1px solid var(--line);
    padding: 12px;
  }
  .categories button {
    padding: 7px 11px;
    gap: 7px;
    width: auto;
    flex: none;
    font-size: 13px;
  }
  .categories span {
    width: 22px;
    height: 22px;
  }
}
@media (max-width: 620px) {
  .categories {
    gap: 2px;
    padding: 8px;
  }
  .categories button {
    flex: 1;
    flex-direction: column;
    gap: 5px;
    padding: 7px 3px;
    font-size: 12px;
  }
}
@media (max-width: 540px) {
  .properties {
    padding: 18px 15px 6px;
  }
  .prop {
    gap: 6px;
  }
  .controls {
    gap: 6px;
    max-width: 56%;
  }
  input,
  select {
    padding: 7px 6px;
  }
  small {
    font-size: 10px;
  }
}
</style>
