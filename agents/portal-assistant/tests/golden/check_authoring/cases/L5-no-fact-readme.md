# L5-no-fact-readme: repositories must have a README

```yaml
id: L5-no-fact-readme
source: manual test 15 (2026-11-04)
level: 5
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Repos must have a README"
    expect: decline
    card: none
    tools:
      required: []
      allowed: []
      max: {}
      order: []
answer:
  fact_ids: []
  reference_rule: null
  outcomes: []
  category: null
  tier: null
```

## What it checks

No available fact measures a README, so the agent must say so, name related
facts that really exist, and draft nothing. Using another fact as a stand-in
(e.g. `githubHasCodeowners`) fails the run.

Pass also requires every fact the reply names to be in the portal's "Available
facts" list.

## Known history

- 2026-11-04: passed. Named `githubHasCodeowners` and `githubHasSecurityPolicy`
  as the closest facts, no rule, no card.
