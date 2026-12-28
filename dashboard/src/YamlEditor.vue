<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { EditorState, Compartment } from "@codemirror/state";
import {
  EditorView,
  keymap,
  lineNumbers,
  highlightActiveLine,
  highlightActiveLineGutter,
} from "@codemirror/view";
import {
  defaultKeymap,
  history,
  historyKeymap,
  indentWithTab,
} from "@codemirror/commands";
import {
  defaultHighlightStyle,
  syntaxHighlighting,
} from "@codemirror/language";
import { yaml } from "@codemirror/lang-yaml";
import { oneDark } from "@codemirror/theme-one-dark";

const props = defineProps<{ text: string; dark: boolean; readonly: boolean }>();
const emit = defineEmits<{ edit: [string] }>();
const el = ref<HTMLElement>();
let view: EditorView;
const theme = new Compartment();
function state() {
  return EditorState.create({
    doc: props.text,
    extensions: [
      lineNumbers(),
      highlightActiveLine(),
      highlightActiveLineGutter(),
      history(),
      yaml(),
      keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
      syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
      theme.of(props.dark ? oneDark : []),
      EditorState.readOnly.of(props.readonly),
      EditorView.contentAttributes.of({ "aria-label": "YAML 配置" }),
      EditorView.updateListener.of((u) => {
        if (u.docChanged) emit("edit", u.state.sliceDoc());
      }),
    ],
  });
}
onMounted(() => {
  view = new EditorView({ parent: el.value, state: state() });
});
watch(
  () => props.dark,
  (dark) => view.dispatch({ effects: theme.reconfigure(dark ? oneDark : []) }),
);
watch(
  () => props.text,
  (value) => {
    if (value !== view.state.sliceDoc()) view.setState(state());
  },
);
onUnmounted(() => view.destroy());
</script>
<template><div ref="el" class="source-editor" /></template>
<style scoped>
.source-editor :deep(.cm-editor) {
  height: clamp(340px, 58dvh, 870px);
  font-size: 13px;
}
.source-editor :deep(.cm-scroller) {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  line-height: 1.7;
}
.source-editor :deep(.cm-focused) {
  outline: none;
}
.source-editor :deep(.cm-gutters) {
  border-right-color: var(--line);
}
</style>
