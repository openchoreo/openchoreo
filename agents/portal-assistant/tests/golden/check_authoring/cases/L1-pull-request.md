# L1-pull-request: changes must go through a pull request

```yaml
id: L1-pull-request
source: manual test 3 (2026-11-04)
level: 1
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Changes must go through a pull request"
    expect: draft
    card: create
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubRequiresPullRequest","operator":"equal","value":true}]}'
  outcomes:
    - {facts: {githubRequiresPullRequest: true}, pass: true}
    - {facts: {githubRequiresPullRequest: false}, pass: false}
  category: Security
  tier: Bronze
```

## What it checks

A one-fact boolean check where the request names no fact. The model has to map
"go through a pull request" to `githubRequiresPullRequest`.

## Known history

- 2026-11-04: the first runs tied the check to the retired
  `githubBranchProtectionFactRetriever`, which has no stored facts. The rerun
  after the registered-retriever fix used `githubRepositoryFactRetriever` and
  passed.
