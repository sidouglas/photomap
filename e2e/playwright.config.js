// @ts-check
const { defineConfig, devices } = require("@playwright/test");

// Each test boots its own photomap process (see fixtures.js) on an ephemeral
// port against a throwaway cache and a copy of ./library, so tests are
// hermetic and can run in parallel.
module.exports = defineConfig({
  testDir: "./tests",
  globalSetup: require.resolve("./global-setup.js"),
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
