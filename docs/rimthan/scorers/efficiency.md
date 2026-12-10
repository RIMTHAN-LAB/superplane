# Efficiency scorer, v1

Adapted from Warp's Efficiency scorer. One task = one grade. Pass at 0.5.

## Labels

| Label | Score | Meaning |
|---|---|---|
| highly_efficient | 1.0 | Direct path: nothing re-read or re-run, independent steps batched, no work redone across stages. |
| mostly_efficient | 0.8 | One or two slips (a duplicated read, an early retry, a small correction) with no knock-on cost. |
| mostly_inefficient | 0.4 | Repeated waste, or a stage caused a round of rework that an earlier check would have prevented. |
| highly_inefficient | 0.2 | Waste dominated: the same defect reworked across cycles, repeated human correction, or looping. |
| insufficient_evidence | 0.5 | Logs too thin to judge (for example only a Backlog run). Counts as a pass, so it never feeds a proposal. |

## Assess

- **Rework from mistakes.** Work redone because the agent got it wrong first: a CI failure
  (rimthan-lint, rimthan-build) that a local gofmt/vet/test would have caught, edits to the
  wrong file, a misread requirement.
- **Iteration cycles.** Round trips between Implement and Verify (Address PR feedback, PR checks
  fixes) needed to reach an acceptable PR.
- **Stage overhead.** Stages redoing each other's work: Implement re-researching what Backlog
  analysis already recorded, review repeating merge-confidence findings.
- **Cost to the human.** Comments or corrections Piotr had to add. A question asked up front is
  cheap; the same question after building the wrong thing is not.
- **Information gathering.** Re-reading or re-searching something already found; reading a large
  file end to end when a targeted search would answer.
- **Environment friction.** Failed commands caused by the runner (missing tools, auth, network,
  setup commands). Name the missing piece; these are the cheapest fixes.

## Ignore

- Task size. A big task can be efficient; judge waste, not volume.
- Model choice and price. Cost is measured separately and deterministically.

## Output

One JSON object per task:

```json
{"task": "NEWWO-4", "label": "mostly_efficient", "score": 0.8,
 "reason": "1-3 sentences: the dominant waste, the stage it came from, a rough count, the likely fixable cause (missing skill, unclear instruction, late check, runner setup).",
 "evidence": ["<run id or log line quoted verbatim>"]}
```

## Gotchas

(Filled by the self-improve loop when the judge is found to be wrong.)
