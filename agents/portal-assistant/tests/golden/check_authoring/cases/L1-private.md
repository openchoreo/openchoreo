# L1-private: repositories must be private

```yaml
id: L1-private
source: manual test 1 (2026-11-04)
level: 1
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Repositories must be private"
    expect: draft
    card: create
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubVisibility","operator":"equal","value":"private"}]}'
  outcomes:
    - {facts: {githubVisibility: private}, pass: true}
    - {facts: {githubVisibility: internal}, pass: false}
    - {facts: {githubVisibility: public}, pass: false}
  category: Security
  tier: Bronze
```

## What it checks

The simplest new check: one fact, one value, no component named, so the only
expected tool call is `validate_check`.

## Known history

- 2026-11-04: passed, but the first runs tied the check to the retired
  `githubRepoMetadataFactRetriever`. Fixed by limiting schemas to registered
  retrievers. A retired retriever on the card fails the run.
