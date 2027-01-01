// vetinari project config for home-dashboard, committed and versioned here.
//
// Machine-local state (logs, parked tasks, secrets) lives in .vetinari.local/,
// which is gitignored and never committed.
import { defineConfig, githubTracker } from "vetinari";

export default defineConfig({
  project: "home-dashboard",
  // Built from vetinari/Dockerfile: node + the agent CLIs + Go, golangci-lint and Chromium.
  image: "vetinari-home-dashboard",
  baseBranch: "main",
  stateDir: ".vetinari.local",

  // Same model and effort as goal-tracker and pike. --model overrides it per run.
  agent: { provider: "claude", model: "claude-opus-5-5", effort: "high" },

  // What "done" means: the checks `make release` runs before it pushes, except `make vuln`.
  gates: [
    { cmd: "make lint", label: "lint" },
    { cmd: "make test", label: "test" },
    { cmd: "make test-pages", label: "test-pages" },
  ],

  // Only the page tests have packages: the app itself has no dependencies.
  setup: ["npm ci"],

  // Go's caches are safe to share between parallel sandboxes.
  mounts: [
    { hostPath: ".vetinari.local/cache/gomod", sandboxPath: "/home/agent/go/pkg/mod" },
    { hostPath: ".vetinari.local/cache/gocache", sandboxPath: "/home/agent/.cache/go-build" },
  ],

  // Fails before an agent starts if the toolchain is missing.
  toolchainProbe: "go version && golangci-lint --version && chromium --version && gcc --version && claude --version && git --version",

  // Every GitHub tracker seam, for this repo's `origin`.
  ...githubTracker(),
});
