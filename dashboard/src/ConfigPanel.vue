<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from "vue";
import {
  FileSliders,
  ShieldCheck,
  LockKeyhole,
  RotateCcw,
  History,
  CheckCircle2,
  AlertCircle,
} from "@lucide/vue";
import { diffLines } from "diff";
import { parseDocument } from "yaml";
import ConfigForm from "./ConfigForm.vue";
import YamlEditor from "./YamlEditor.vue";

defineProps<{ dark: boolean }>();
interface Snapshot {
  yaml: string;
  runtime: string;
  version: string;
  writable: boolean;
  admin: boolean;
  enabled: boolean;
  backupEnabled: boolean;
  backups: string[] | null;
  overrides: string[] | null;
  diverged: boolean;
}
const modes = ["表单", "YAML", "运行中", "备份"];
const mode = ref(0);
const data = ref<Snapshot>();
const draft = ref("");
const dirty = computed(() => !!data.value && draft.value !== data.value.yaml);
const busy = ref(false);
const error = ref("");
const message = ref("");
const modal = ref<HTMLDialogElement>();
const pending = ref({
  action: "",
  backup: "",
  preview: "",
  authChanged: false,
});
const actionName = computed(() =>
  pending.value.action === "restore"
    ? "恢复配置"
    : pending.value.action === "apply"
      ? "仅应用"
      : "保存并应用",
);
const changes = computed(() => {
  const parts = diffLines(data.value?.yaml ?? "", pending.value.preview, {
    timeout: 300,
  });
  return parts?.filter((part) => part.added || part.removed) ?? null;
});
const reason = computed(() => {
  const s = data.value;
  if (!s?.yaml) return "未读取到可安全编辑的明文文件，仅展示运行配置。";
  if (!s.enabled)
    return "写入已关闭。请在服务器配置中启用 dashboardConfigWrite。";
  if (!s.admin) return "需要使用具有 dashboardConfig 权限的管理员账号登录。";
  return "";
});
function edit(value: string) {
  message.value = error.value = "";
  draft.value = value;
}
function canLeave() {
  return !busy.value && (!dirty.value || confirm("放弃尚未保存的配置草稿？"));
}
function beforeUnload(e: BeforeUnloadEvent) {
  if (dirty.value || busy.value) {
    e.preventDefault();
    e.returnValue = true;
  }
}
async function request(body?: object, job = "") {
  const res = await fetch(
    "/config" + (job ? "?job=" + encodeURIComponent(job) : ""),
    {
      cache: "no-store",
      signal: AbortSignal.timeout(12000),
      ...(body
        ? {
            method: "POST",
            headers: {
              "Content-Type": "application/json",
              "X-MediaMTX-Config": "1",
            },
            body: JSON.stringify(body),
          }
        : {}),
    },
  );
  const result = await res.json().catch(() => null);
  if (!res.ok || !result)
    throw Error(
      result?.error ??
        (res.status === 401 || res.status === 403
          ? "权限不足，请重新登录"
          : "配置请求失败，请刷新后重试"),
    );
  return result;
}
async function task(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  message.value = error.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "无法连接服务器";
  } finally {
    busy.value = false;
  }
}
async function load(keep = false) {
  const next: Snapshot = await request();
  data.value = next;
  if (!keep || !next.writable) draft.value = next.yaml;
  if (!next.yaml || (mode.value === 3 && !next.writable)) mode.value = 2;
}
function reload() {
  if (canLeave()) void task(() => load());
}
defineExpose({ reload, canLeave });
onMounted(() => {
  reload();
  window.addEventListener("beforeunload", beforeUnload);
});
onUnmounted(() => window.removeEventListener("beforeunload", beforeUnload));
function payload(action: string, backup: string) {
  return {
    action,
    version: data.value?.version,
    backup,
    yaml: backup ? "" : draft.value,
  };
}
function prepare(action: string, backup = "") {
  if (backup && dirty.value && !canLeave()) return;
  void task(async () => {
    if (!backup) {
      const issue = parseDocument(draft.value, { prettyErrors: false })
        .errors[0];
      if (issue) {
        const line = draft.value.slice(0, issue.pos[0]).split("\n").length;
        throw Error(
          "YAML 第 " + line + " 行附近存在语法错误，请检查缩进和标点",
        );
      }
    }
    const result = await request(payload("validate", backup));
    if (action === "validate") {
      message.value = "配置校验通过，尚未应用";
      return;
    }
    pending.value = { action, backup, ...result };
    modal.value?.showModal();
  });
}
function submit() {
  modal.value?.close();
  void task(async () => {
    const { action, backup } = pending.value;
    const { job } = await request(payload(action, backup));
    message.value = "等待服务重新加载…";
    let result;
    for (let i = 0; i < 16; i++) {
      await new Promise((resolve) => setTimeout(resolve, 350));
      try {
        result = await request(undefined, job);
        break;
      } catch {
        /* The Dashboard listener may be restarting. */
      }
    }
    message.value = "";
    if (!result) throw Error("暂时无法确认结果，请重新登录并核对运行配置");
    if (result.error) throw Error(result.error);
    await load(action === "apply");
    message.value =
      action === "apply"
        ? "已临时应用，磁盘文件未修改"
        : action === "restore"
          ? "已恢复备份并应用"
          : "已保存并应用";
  });
}
function date(name: string) {
  const iso = name.replace(
    /^(....)(..)(..)T(..)(..)(..)\.(...).*/,
    "$1-$2-$3T$4:$5:$6.$7Z",
  );
  return new Date(iso).toLocaleString("zh-CN", { hour12: false });
}
</script>

<template>
  <div class="config">
    <div v-if="!data" class="empty">{{ error || "正在读取配置…" }}</div>
    <template v-else>
      <section class="panel">
        <header class="bar">
          <div class="file">
            <FileSliders :size="21" /> mediamtx.yml
            <span :class="{ writable: data.writable }"
              ><ShieldCheck v-if="data.writable" :size="13" /><LockKeyhole
                v-else
                :size="12"
              />{{ data.writable ? "可编辑" : "只读" }}</span
            >
          </div>
          <div class="segments">
            <template v-for="(s, i) in modes" :key="s">
              <button
                v-if="
                  i === 2 || (i === 3 && data.writable) || (i < 2 && data.yaml)
                "
                :aria-pressed="i === mode"
                @click="mode = i"
              >
                {{ s }}
              </button>
            </template>
          </div>
        </header>
        <div
          v-if="reason || data.diverged || data.overrides?.length"
          class="notes"
        >
          <p v-if="reason">{{ reason }}</p>
          <p v-if="data.diverged">
            运行配置与文件不一致。应用文件会覆盖临时设置和 Control API 的修改。
          </p>
          <p v-if="data.overrides?.length">
            环境变量优先于文件 · {{ data.overrides.join("、") }}
          </p>
        </div>
        <ConfigForm
          v-if="mode === 0"
          :text="draft"
          :readonly="!data.writable || busy"
          @edit="edit"
          @yaml="mode = 1"
          @error="error = $event"
        />
        <template v-else-if="mode === 1 || mode === 2">
          <p class="caption">
            {{
              mode === 2
                ? "当前生效的配置，含默认值与环境变量覆盖，只读。"
                : "保留原位的脱敏占位符将沿用原值。输入新值可替换，新增密钥在草稿中可见。"
            }}
          </p>
          <YamlEditor
            :inert="busy"
            :key="mode + '-' + data.version"
            :text="mode === 1 ? draft : data.runtime"
            :readonly="mode === 2 || !data.writable"
            :dark="dark"
            @edit="edit"
          />
        </template>
        <div v-else class="backups">
          <div v-if="!data.backups?.length" class="empty">
            <History :size="25" />{{
              data.backupEnabled
                ? "暂无备份，保存时将保留最近 10 个版本"
                : "未启用自动备份"
            }}
          </div>
          <div v-else v-for="name in data.backups" :key="name" class="bar">
            <span><History :size="16" />{{ date(name) }}</span>
            <button :disabled="busy" @click="prepare('restore', name)">
              恢复配置
            </button>
          </div>
        </div>
      </section>
      <div class="footer panel" v-if="data.writable || error || message">
        <span v-if="error" role="alert" class="error"
          ><AlertCircle :size="16" />{{ error }}</span
        >
        <span v-else-if="message" role="status" class="success"
          ><CheckCircle2 :size="16" />{{ message }}</span
        >
        <span v-else-if="mode === 3">{{
          data.backupEnabled ? "最多保留 10 个版本" : "自动备份已关闭"
        }}</span>
        <span v-else
          >{{ dirty ? "草稿未保存" : "未修改" }} ·
          {{ data.backupEnabled ? "自动备份已开启" : "自动备份已关闭" }}</span
        >
        <div v-if="data.writable && mode < 2" class="commands">
          <button :disabled="!dirty || busy" @click="edit(data.yaml)">
            <RotateCcw :size="14" />撤销
          </button>
          <button :disabled="busy" @click="prepare('validate')">校验</button>
          <button
            :disabled="busy || (!dirty && !data.diverged)"
            class="soft"
            @click="prepare('apply')"
          >
            仅应用
          </button>
          <button
            :disabled="busy || (!dirty && !data.diverged)"
            class="primary"
            @click="prepare('save')"
          >
            保存并应用
          </button>
        </div>
      </div>
      <dialog v-if="data.writable" ref="modal">
        <h2>{{ actionName }}</h2>
        <p>
          {{
            pending.action === "apply"
              ? "只更新运行配置，重启后会从磁盘重新加载。"
              : "将替换磁盘文件并更新运行配置。" +
                (data.backupEnabled
                  ? "写入前会备份原文件。"
                  : "当前未启用备份。")
          }}
        </p>
        <p v-if="pending.backup">将恢复 {{ date(pending.backup) }} 的版本。</p>
        <p class="risk">
          应用完整配置会覆盖临时修改，监听地址和协议变更可能中断连接。{{
            pending.authChanged ? "鉴权已修改，可能需要重新登录。" : ""
          }}
        </p>
        <p v-if="data.overrides?.length">
          环境变量将覆盖文件设置 · {{ data.overrides.join("、") }}
        </p>
        <div class="diff" v-if="changes?.length">
          <pre
            v-for="(part, i) in changes"
            :key="i"
            :class="part.added ? 'add' : 'remove'"
            >{{
              part.value
                .trimEnd()
                .split("\n")
                .map((l) => (part.added ? "+ " : "− ") + l)
                .join("\n")
            }}</pre
          >
        </div>
        <p v-else>
          {{
            changes
              ? "脱敏后未发现可见差异，请核对敏感字段和运行配置。"
              : "变更过多，无法展示差异。"
          }}
        </p>
        <div class="commands">
          <button @click="modal?.close()">取消</button
          ><button class="primary" @click="submit">{{ actionName }}</button>
        </div>
      </dialog>
    </template>
  </div>
</template>
<style scoped>
.config {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--gap);
  min-width: 0;
}
.bar,
.file,
.footer,
.commands,
.config span {
  display: flex;
  align-items: center;
  gap: 9px;
}
.bar,
.footer {
  justify-content: space-between;
  padding: 18px 24px;
  flex-wrap: wrap;
}
.bar {
  border-bottom: 1px solid var(--line);
}
.file {
  font-size: 16px;
  font-weight: 600;
}
.file > svg,
.backups button {
  color: var(--accent);
}
.file span {
  font-size: 12px;
  gap: 4px;
  border-radius: 30px;
  background: var(--inset);
  color: var(--muted);
  font-weight: 500;
  padding: 4px 9px;
}
.file .writable,
.success {
  color: #099f72;
}
.file .writable {
  background: #0eb87b14;
}
.notes,
.caption {
  background: color-mix(in srgb, var(--accent) 5%, transparent);
  color: var(--text);
  padding: 12px 24px;
  border-bottom: 1px solid var(--line);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.footer {
  padding: 14px 21px;
  position: sticky;
  bottom: 16px;
  z-index: 2;
  backdrop-filter: blur(20px);
  font-size: 13px;
  color: var(--muted);
}
.footer span {
  flex: 1;
  min-width: 150px;
}
.footer :deep(svg) {
  flex: none;
}
.commands {
  gap: 15px;
  justify-content: flex-end;
  color: var(--text);
  font-weight: 550;
}
.commands button {
  gap: 5px;
  white-space: nowrap;
}
.soft {
  border-radius: 12px;
  padding: 10px 16px;
  color: var(--accent);
  background: color-mix(in srgb, var(--accent) 10%, transparent);
}
.error {
  color: #e14a40;
}
dialog {
  padding: 26px;
  width: min(640px, 94vw);
  overflow-wrap: anywhere;
}
h2 {
  font-size: 21px;
  font-weight: 650;
}
dialog p {
  margin-top: 12px;
  color: var(--text);
}
.risk {
  color: #c28121;
}
.diff {
  margin-top: 16px;
  overflow: auto;
  max-height: 40dvh;
  background: var(--inset);
  border-radius: 12px;
}
pre {
  padding: 7px 11px;
  font:
    13px/1.65 ui-monospace,
    monospace;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.add {
  background: #0fb87820;
}
.remove {
  background: #ef514d20;
}
dialog .commands {
  margin-top: 22px;
  gap: 24px;
}
@media (max-width: 680px) {
  .bar,
  .footer {
    padding: 14px 15px;
    gap: 14px;
  }
  .footer {
    bottom: calc(82px + env(safe-area-inset-bottom));
  }
  .commands {
    gap: 10px;
    flex-wrap: wrap;
  }
  .footer .commands {
    width: 100%;
    justify-content: space-between;
  }
  .primary,
  .soft {
    padding: 9px 10px;
  }
  .notes,
  .caption {
    padding: 10px 15px;
    font-size: 12px;
  }
}
</style>
