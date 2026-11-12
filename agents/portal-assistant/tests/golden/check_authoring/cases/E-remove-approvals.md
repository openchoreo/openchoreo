# E-remove-approvals: drop one condition from a two-condition check

```yaml
id: E-remove-approvals
source: manual test 21 (2026-11-04), rerun 21.1
level: E
runs: 5
min_pass: 5
setup:
  launcher: edit
  seed_check:
    name: "Main branch must be protected and require 2 approvals"
    description: "Fails if the evaluated branch is not protected or requires fewer than 2 approving reviews"
    how_to_pass: ""
    fact_ids: [githubRepositoryFactRetriever]
    rule: '{"all":[{"fact":"githubBranchProtected","operator":"equal","value":true},{"fact":"githubRequiredApprovingReviewCount","operator":"greaterThanInclusive","value":2}]}'
turns:
  - user: "Remove the approval requirement"
    expect: step1
    card: none
    tools:
      required: []
      allowed: []
      max: {}
      order: []
  - user: "yes"   # or the number of the option that keeps only branch protection
    expect: step2
    card: update
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubBranchProtected","operator":"equal","value":true}]}'
  outcomes:
    - {facts: {githubBranchProtected: true, githubRequiredApprovingReviewCount: 0}, pass: true}
    - {facts: {githubBranchProtected: true, githubRequiredApprovingReviewCount: 3}, pass: true}
    - {facts: {githubBranchProtected: false, githubRequiredApprovingReviewCount: 2}, pass: false}
    - {facts: {githubBranchProtected: false, githubRequiredApprovingReviewCount: 0}, pass: false}
  category: null   # not shown on edit replies
  tier: null
```

## What it checks

Removing one condition and keeping the other one exactly as it was. The
outcomes table catches the failures to watch for:

| Wrong rule | Row it fails |
|---|---|
| `githubBranchProtected equal false` (the kept condition flipped) | protected → pass |
| The approvals condition kept (`≥ 2`) | protected with 0 approvals → pass |
| The approvals condition reversed (`< 2`) | protected with 3 approvals → pass |
| Both conditions removed, or an empty `all` | unprotected → fail |

The suggested Name and Description must no longer mention approvals; the
11-04 result was "Main branch must be protected" / "Fails if the evaluated
branch is not protected". The edit card suggests no How to pass text; the
saved one (empty) is kept.

## Known history

- 2026-11-04, test 21: passed. Step 1 appeared, then the rule became
  `githubBranchProtected = true`, with the rename above. The Step 1 message
  ended with the leaked heading "Step 1 — confirm the change".
- Rerun 21.1 after commit `9bbbfe34d`: passed, one proposal, no leaked heading.
- Step 1 is enforced only by the prompt.
- 2026-11-09: How to pass suggestions removed from the agent (saved on branch
  `save/how-to-pass-2026-11-09`). Edit cards now suggest only Name and
  Description; runs before this date were graded with How to pass.
- Seed check in the local database on 2026-11-10: `Main branch must be
  protected and require 2 approvals`, id `e2f1278f-b927-417f-ac0f-a46b811d21ab`,
  draft, matching `seed_check`.
