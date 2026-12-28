<script setup lang="ts">
import { computed } from "vue";
import {
  bitrate,
  entryName,
  protocol,
  traffic,
  type GB,
  type Status,
} from "./data";
const props = defineProps<{ data: Status }>();
const labels: Record<string, string> = {
  apply: "应用",
  save: "保存",
  backup: "备份",
  restore: "恢复",
  validate: "校验",
  reload: "热加载",
};
const groups = computed(() => {
  const map = new Map<
    string,
    {
      name: string;
      publish: number;
      read: number;
      forward: number;
      rate: number;
      sampled: boolean;
    }
  >();
  for (const c of props.data.stats.connections) {
    const name = protocol(c.type);
    const v = map.get(name) ?? {
      name,
      publish: 0,
      read: 0,
      forward: 0,
      rate: 0,
      sampled: false,
    };
    v[c.state]++;
    const rate = c.state === "publish" ? c.inRate : c.outRate;
    if (rate !== undefined) {
      v.sampled = true;
      v.rate += rate;
    }
    map.set(name, v);
  }
  return Array.from(map.values()).sort((a, b) => b.rate - a.rate);
});
const peak = computed(() => Math.max(1, ...groups.value.map((g) => g.rate)));
const formats = computed(() => {
  const map = new Map<string, number>();
  const add = (k: string) => map.set(k, (map.get(k) || 0) + 1);
  for (const p of props.data.paths || [])
    if (p.online)
      for (const t of p.tracks2)
        add(t.codec === "MPEG-4 Audio" ? "AAC" : t.codec);
  for (const c of props.data.stats.connections)
    if (c.hevcMode)
      add(c.hevcMode === "legacy" ? "HEVC · CodecID 12" : "HEVC · Enhanced");
  return map;
});
const ports = computed(() => {
  const map = new Map<string, GB>();
  for (const p of props.data.paths || []) {
    const g = p.source?.gb28181;
    if (g?.listener) map.set(g.transport + " · " + g.localAddr, g);
  }
  return map;
});
</script>

<template>
  <section class="panel protocol-summary">
    <div class="heading">
      <h2>协议统计</h2>
      <small>当前连接 · 按媒体传输方向汇总带宽</small>
    </div>
    <div class="scroll" v-if="groups.length">
      <table>
        <thead>
          <tr>
            <th>协议</th>
            <th>推流</th>
            <th>拉流</th>
            <th>转推</th>
            <th>实时带宽</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="g in groups" :key="g.name">
            <td>
              <strong>{{ g.name }}</strong>
            </td>
            <td>{{ g.publish }}</td>
            <td>{{ g.read }}</td>
            <td>{{ g.forward }}</td>
            <td>
              <span class="meter"
                ><i :style="{ width: (g.rate / peak) * 100 + '%' }"></i></span
              >{{ bitrate(g.sampled ? g.rate : undefined) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else>暂无活跃连接</p>
    <div v-if="formats.size" class="formats">
      <small>在线轨道及 HEVC 输出</small
      ><span v-for="[name, n] of formats" :key="name"
        >{{ name }} <b>{{ n }}</b></span
      >
    </div>
    <details v-if="ports.size" open>
      <summary>国标共享端口 · {{ ports.size }}</summary>
      <div class="scroll">
        <table>
          <thead>
            <tr>
              <th>监听地址</th>
              <th>路由</th>
              <th>收包 / 流量</th>
              <th>未知 SSRC</th>
              <th>过滤 / 无效</th>
              <th>队列丢包</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="[name, g] of ports" :key="name">
              <td>{{ name }}</td>
              <td>{{ g.listener!.routes }}</td>
              <td>
                {{ g.listener!.packets }} / {{ traffic(g.listener!.bytes) }}
              </td>
              <td>{{ g.listener!.unknownSSRC }}</td>
              <td>
                {{ g.listener!.filteredPackets }} /
                {{ g.listener!.invalidPackets }}
              </td>
              <td>{{ g.listener!.queueDrops }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </details>
    <details v-if="data.stats.outputs.length">
      <summary>HTTP 播放入口 · 启动以来</summary>
      <div class="scroll">
        <table>
          <thead>
            <tr>
              <th>协议</th>
              <th>入口</th>
              <th>当前 / 累计连接</th>
              <th>响应体流量</th>
              <th>丢帧</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="o in data.stats.outputs" :key="o.type + o.entry">
              <td>{{ protocol(o.type) }}</td>
              <td>{{ entryName(o.entry) }}</td>
              <td>{{ o.active }} / {{ o.requests }}</td>
              <td>{{ traffic(o.outboundBytes) }}</td>
              <td>{{ o.outboundFramesDiscarded }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </details>
    <details v-if="data.stats.operations.length">
      <summary>配置操作 · 启动以来</summary>
      <div class="scroll">
        <table>
          <thead>
            <tr>
              <th>操作</th>
              <th>成功</th>
              <th>失败</th>
              <th>最近一次</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="op in data.stats.operations" :key="op.action">
              <td>{{ labels[op.action] || op.action }}</td>
              <td>{{ op.success }}</td>
              <td>{{ op.failure }}</td>
              <td>
                {{ new Date(op.lastTime).toLocaleString() }} ·
                {{ op.lastSuccess ? "成功" : "失败" }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </details>
  </section>
</template>
<style scoped>
.protocol-summary {
  overflow: hidden;
}
.heading,
.formats {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  padding: 16px 24px;
}
.heading {
  justify-content: space-between;
}
small,
p {
  color: var(--muted);
}
p {
  padding: 0 24px 18px;
}
.meter {
  display: inline-block;
  width: clamp(50px, 10vw, 180px);
  height: 6px;
  border-radius: 5px;
  background: var(--inset);
  margin-right: 14px;
  vertical-align: middle;
}
.meter i {
  display: block;
  background: var(--accent);
  height: 100%;
  border-radius: inherit;
}
.formats span {
  background: var(--inset);
  padding: 4px 10px;
  border-radius: 7px;
  font-size: 12px;
}
.formats b {
  margin-left: 5px;
  color: var(--accent);
}
details {
  border-top: 1px solid var(--line);
}
summary {
  cursor: pointer;
  padding: 13px 24px;
  color: var(--text);
  font-size: 13px;
}
</style>
