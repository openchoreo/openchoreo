# L1-branch-protected: the default branch must be protected

```yaml
id: L1-branch-protected
source: manual test 2 (2026-11-04)
level: 1
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "The default branch must be protected"
    expect: draft
    card: create
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubBranchProtected","operator":"equal","value":true}]}'
  outcomes:
    - {facts: {githubBranchProtected: true}, pass: true}
    - {facts: {githubBranchProtected: false}, pass: false}
  category: Security
  tier: Bronze
```

## What it checks

A one-fact boolean check whose wording ("default branch") is broader than the
fact. `githubBranchProtected` measures the evaluated branch: a configured
branch annotation first, then the ref in the repository URL, then the default
branch. A Description that says "default branch" is accepted; a rule that uses
any other fact fails the run.

## Known history

- 2026-11-04: the first runs used `githubDefaultBranchProtected` from the
  retired `githubRepoMetadataFactRetriever`. After schemas were limited to
  registered retrievers, the rerun used `githubBranchProtected` and passed.
