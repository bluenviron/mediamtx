import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  build: {
    outDir: "../internal/dashboard/dist",
    emptyOutDir: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("/node_modules/zrender/")) return "zrender";
          if (id.includes("/node_modules/echarts/")) return "echarts";
        },
      },
    },
    license: { fileName: "licenses.md" },
  },
  server: {
    proxy: {
      "/config": "http://127.0.0.1:8088",
      "/kick": "http://127.0.0.1:8088",
      "/status": "http://127.0.0.1:8088",
      "/media": "http://127.0.0.1:8088",
    },
  },
});
