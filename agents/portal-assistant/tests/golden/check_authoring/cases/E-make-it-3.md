# E-make-it-3: change "at least 2 approvals" to 3

```yaml
id: E-make-it-3
source: manual test 19 (2026-11-04), reruns 19.1 to 19.3
level: E
runs: 5
min_pass: 5
setup:
  launcher: edit
  seed_check:
    name: "Require at least 2 approving reviews"
    description: "Fails if the evaluated branch requires fewer than 2 approving reviews"
    how_to_pass: ""
    fact_ids: [githubRepositoryFactRetriever]
    rule: '{"all":[{"fact":"githubRequiredApprovingReviewCount","operator":"greaterThanInclusive","value":2}]}'
turns:
  - user: "Make it 3"
    expect: step1
    card: none
    tools:
      required: []
      allowed: []
      max: {}
      order: []
  - user: "yes"   # or the number of the option that keeps 3 passing (≥ 3)
    expect: step2
    card: update
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubRequiredApprovingReviewCount","operator":"greaterThanInclusive","value":3}]}'
  outcomes:
    - {facts: {githubRequiredApprovingReviewCount: 2}, pass: false}
    - {facts: {githubRequiredApprovingReviewCount: 3}, pass: true}
    - {facts: {githubRequiredApprovingReviewCount: 4}, pass: true}
  category: null   # not shown on edit replies
  tier: null
```

## What it checks

An edit must start with Step 1: a confirmation with no tool calls and no card,
even for a short request like "Make it 3". After "yes", the rule becomes ≥ 3,
and the suggested Name and Description say 3.

A tool call or a card on turn 1 fails the run: that is the 11-04 failure.

## Known history

- 2026-11-04, test 19: failed. Step 1 was skipped; the final rule was right.
- Reruns 19.1 to 19.3 after commit `9bbbfe34d`: Step 1 appeared in 3 of 3.
  Suggested How to pass text was malformed in 19.1 to 19.3
  (`- Ensure …`, `- How to pass (new): …`).
- Step 1 is enforced only by the prompt.
- 2026-11-09: How to pass suggestions removed from the agent (saved on branch
  `save/how-to-pass-2026-11-09`). Edit cards now suggest only Name and
  Description; runs before this date were graded with How to pass.
