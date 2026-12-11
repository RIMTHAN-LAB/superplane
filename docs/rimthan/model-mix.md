# Mixed model setup

In this workspace, the Implement stage writes code with Codex.
The merge-confidence and review-request stages review each pull request with Claude Code, so a second model family checks the work.

Each automation can choose its agent harness in the workspace YAML with `with.agent.harness`.
