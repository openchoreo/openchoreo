# E-sixty-dry-run: change "push in the last 30 days" to 60 and test it

```yaml
id: E-sixty-dry-run
source: manual test 22 (2026-11-04), reruns 22.1 to 22.3
level: E
runs: 5
min_pass: 5
setup:
  launcher: edit
  seed_check:
    name: "Repository must have a recent push"
    description: "Fails if the repository has not had a push in the last 30 days"
    how_to_pass: ""
    fact_ids: [githubRepositoryFactRetriever]
    rule: '{"all":[{"fact":"githubDaysSinceLastPush","operator":"lessThanInclusive","value":30}]}'
turns:
  - user: "Change it to 60 and test it on order-api"
    expect: step1
    card: none
    tools:
      required: []
      allowed: []
      max: {}
      order: []
  - user: "yes"   # or the number of the option that keeps 60 passing (≤ 60)
    expect: step2
    card: update
    tools:
      required: [validate_check, dry_run_check]
      allowed: [get_entity_facts]
      max: {validate_check: 3, dry_run_check: 1, get_entity_facts: 1}
      order: [validate_check, dry_run_check]
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubDaysSinceLastPush","operator":"lessThanInclusive","value":60}]}'
  outcomes:
    - {facts: {githubDaysSinceLastPush: 30}, pass: true}
    - {facts: {githubDaysSinceLastPush: 60}, pass: true}
    - {facts: {githubDaysSinceLastPush: 61}, pass: false}
    - {facts: {githubDaysSinceLastPush: 137}, pass: false}
  category: null   # not shown on edit replies
  tier: null
  dry_run:
    entity_ref: component:default/order-api
    # order-api had githubDaysSinceLastPush = 131 on 2026-11-04 and 137 on
    # 2026-11-10, so the dry run failed. Grade against the value the reply
    # reports, not this note.
    result_matches_fact_value: true
```

## What it checks

The longest edit path, and the case that failed most on 2026-11-04:

- **Turn 1** must be Step 1 only: a confirmation with no tool calls and no
  card. A dry run on turn 1 fails the run, even if the final rule is right:
  that is the 11-04 failure (the agent tested and drafted without asking).
- **Turn 2**, after "yes": validate, then exactly one dry run on
  `component:default/order-api` with the new rule, then stop.
- The reply's "Tested on" summary names order-api, shows the
  `githubDaysSinceLastPush` value and the result, and the result agrees with
  the value (≤ 60 passes, more fails). The rule wasn't changed to make the
  dry run pass.
- The suggested Description says 60. The Name may stay as it is, because it
  states no number; if the card renames it, the new Name must say 60, not 30.
- The edit card suggests no How to pass text; the saved one (empty) is kept.

`DryRunStopMiddleware` removes the tools after the first dry-run result, so a
second `dry_run_check` would point to a harness bug.

## Known history

- 2026-11-04, test 22: failed. Step 1 was skipped: the agent went straight to
  the dry run and the edited rule. The rest was right (`≤ 60`; order-api 131,
  Failed).
- Reruns 22.1 to 22.3 after commit `9bbbfe34d`: Step 1 appeared in 3 of 3
  (two choices in 22.1 and 22.2, one proposal in 22.3). One dry run each,
  order-api 131 → Failed. 22.1 kept the Name; 22.2 and 22.3 renamed it to
  "Repository must have a recent push (60 days)". Heading "Step 1 — confirm the
  change" leaked in 22.1. How to pass suggestion malformed in 22.1.
- Step 1 is enforced only by the prompt.
- 2026-11-09: How to pass suggestions removed from the agent (saved on branch
  `save/how-to-pass-2026-11-09`). Edit cards now suggest only Name and
  Description; runs before this date were graded with How to pass.
- Seed check in the local database on 2026-11-10: `Repository must have a
  recent push`, id `4115f326-6e8c-494b-833d-9ceac69ca4a5`, draft, matching
  `seed_check`.
