// vetinari project config for home-dashboard, committed and versioned here.
//
// Machine-local state (logs, parked tasks, secrets) lives in .vetinari.local/,
// which is gitignored and never committed.
import { defineConfig, githubTracker } from "vetinari";

export default defineConfig({
  project: "home-dashboard",
  // Built from vetinari/Dockerfile: node + the agent CLIs + Go and golangci-lint.
  image: "vetinari-home-dashboard",
  baseBranch: "main",
  stateDir: ".vetinari.local",

  // Same model and effort as goal-tracker and pike. --model overrides it per run.
  agent: { provider: "claude", model: "claude-opus-5-5", effort: "high" },

  // What "done" means: the same checks `make release` runs before it pushes.
  gates: [
    { cmd: "make lint", label: "lint" },
    { cmd: "make test", label: "test" },
  ],

  // The app has no module dependencies, so there is nothing to install.
  setup: [],

  // Go's caches are safe to share between parallel sandboxes.
  mounts: [
    { hostPath: ".vetinari.local/cache/gomod", sandboxPath: "/home/agent/go/pkg/mod" },
    { hostPath: ".vetinari.local/cache/gocache", sandboxPath: "/home/agent/.cache/go-build" },
  ],

  // Fails before an agent starts if the toolchain is missing.
  toolchainProbe: "go version && golangci-lint --version && gcc --version && claude --version && git --version",

  // Every GitHub tracker seam, for this repo's `origin`.
  ...githubTracker(),
});
