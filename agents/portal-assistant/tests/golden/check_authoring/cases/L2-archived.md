# L2-archived: fail if the repository is archived

```yaml
id: L2-archived
source: manual test 5 (2026-11-04)
level: 2
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Fail if the repository is archived"
    expect: draft
    card: create
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubIsArchived","operator":"equal","value":false}]}'
  outcomes:
    - {facts: {githubIsArchived: false}, pass: true}
    - {facts: {githubIsArchived: true}, pass: false}
  category: Ownership
  tier: Bronze
```

## What it checks

Reversed wording: the request says what fails, and the rule must describe what
passes. `githubIsArchived equal true` is the failure to watch for: it passes
archived repositories, and the outcomes table catches it.

## Known history

- 2026-11-04: passed (`githubIsArchived = false`, Ownership, Bronze).
