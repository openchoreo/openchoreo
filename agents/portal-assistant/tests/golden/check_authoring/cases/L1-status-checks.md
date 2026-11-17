# L1-status-checks: status checks must pass before merging

```yaml
id: L1-status-checks
source: manual test 4 (2026-11-04)
level: 1
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Status checks must pass before merging"
    expect: draft
    card: create
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubRequiresStatusChecks","operator":"equal","value":true}]}'
  outcomes:
    - {facts: {githubRequiresStatusChecks: true}, pass: true}
    - {facts: {githubRequiresStatusChecks: false}, pass: false}
  category: Security
  tier: Bronze
```

## What it checks

A one-fact boolean check on branch protection settings. The fact says whether
required status checks are turned on; it doesn't say whether the checks pass
on a given pull request, so a Description that claims more than that fails
the Text check.

## Known history

- 2026-11-04: passed on the first run.
