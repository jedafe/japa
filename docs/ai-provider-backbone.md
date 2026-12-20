# AI provider backbone — metered default, cli override

Production architecture for background AI jobs (extraction, content
generation, classification, moderation, chat). The design contract:

- **Jobs default to platform metered providers.** The dispatcher's category
  chains never include cli providers for unselected traffic — cli kinds are
  fallback-isolated in both directions, so background load can never drift
  onto subscription windows by accident and cli failures never cascade into
  silent metered spend.
- **A cli agent overrides when explicitly selected.** Selection is by model
  id (`devin-cli`) through per-job settings. The dispatch short-circuits to
  the cli provider alone — there is deliberately no fallback onto metered
  providers, because silent metered spend is the failure mode the isolation
  exists to prevent.

## Current production state (2026-12-20)

No metered keys exist yet, so devin-cli is the interim backbone via these
explicit selections:

| Job | Selection setting | Value |
|---|---|---|
| intel extraction | `intel.extraction_model` | `"devin-cli"` |
| content generation (personas, studio) | `ai.model.default.content_generation` | `"devin-cli"` |
| relevance classification | `intel.relevance.classifier_model` | `""` (unset — see below) |

The provider row (`ai_providers.provider_type='devincli'`) carries categories
`["chat","extraction","content_generation","classification"]` — category
membership is what makes a provider *visible to explicit selection*; it never
joins the generic pool.

## When metered keys arrive — the flip runbook

1. **Set `JC_XIAOMI_API_KEY` in the deployment environment** (Token Plan
   `tp-` or pay-as-you-go `sk-`). On boot the server registers Xiaomi MiMo as
   the metered provider for `content_generation`, `chat`, `moderation`,
   `extraction`, and `classification` automatically — no other wiring needed.
   Keys for OpenAI/Anthropic/Groq can alternatively be added as provider rows
   through the control panel; they are stored encrypted in `ai_providers`.
2. **Remove the cli selections** so each job returns to the metered default:
   ```sql
   delete from system_settings where key in
     ('intel.extraction_model', 'ai.model.default.content_generation');
   ```
   Both are read live (`intel.extraction_model` is boot-read — restart or
   deploy to apply).
3. **Leave the categories on the cli provider row.** The override remains
   available per-job at any time by re-setting either selection — useful for
   zero-cost batch work inside subscription windows.

## What not to select cli for

- **Relevance classification.** Borderline yes/no calls are high-frequency
  and tiny — metered pennies. Through cli each one is a ~20k-token agentic
  turn. The capability exists (`intel.relevance.classifier_model =
  "devin-cli"`, generative backend) but is strictly uneconomic; leave it
  unset. With no provider at all the gate fails open — borderline items pass
  through unjudged, a safe default.
- **Moderation.** Inline in user-facing request paths — minute-scale cli
  turns would destroy posting UX. The category is deliberately absent from
  the cli provider row.

## Concurrency and the interactive reservation

The cli gauge (`agent.cli.max_concurrent`, default 2) bounds simultaneous
agent turns. One-shot background turns (extraction, generation) may not
consume the final slot — an operator mid-conversation never finds the agent
permanently busy because a pipeline wave is draining. Gauge-busy is not an
extraction failure: it propagates as `ai.ErrCliBusy`, the worker's retry
machinery backs off two minutes (one turn-slot), and waves drain a slot at a
time. Expect roughly one document per 2–3 minutes of continuous pipeline
extraction per free slot; unchanged content costs nothing (content-hash
detection + 24h extraction cache).
