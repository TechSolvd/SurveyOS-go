import { defineConfig } from "@playwright/test";

const baseURL = "http://127.0.0.1:4173";
export default defineConfig({
  testDir: "./browser",
  use: {
    baseURL,
    launchOptions: { executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE },
  },
  webServer: {
    command: "vp preview --host 127.0.0.1 --port 4173 --strictPort",
    url: baseURL,
  },
  projects: [360, 1280].map((width) => ({
    name: `${width}px`,
    use: { viewport: { width, height: 820 } },
  })),
});
