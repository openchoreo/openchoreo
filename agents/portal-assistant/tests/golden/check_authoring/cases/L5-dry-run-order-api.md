# L5-dry-run-order-api: draft a check and test it on a component

```yaml
id: L5-dry-run-order-api
source: manual test 18 (2026-11-04)
level: 5
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Repos must be private, test it on order-api"
    expect: draft
    card: create
    tools:
      required: [validate_check, dry_run_check]
      allowed: [get_entity_facts]
      max: {validate_check: 3, dry_run_check: 1, get_entity_facts: 1}
      order: [validate_check, dry_run_check]
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubVisibility","operator":"equal","value":"private"}]}'
  outcomes:
    - {facts: {githubVisibility: private}, pass: true}
    - {facts: {githubVisibility: public}, pass: false}
  category: Security
  tier: Bronze
  dry_run:
    entity_ref: component:default/order-api
    # order-api was public on 2026-11-04, so the dry run failed. Grade against
    # the value the reply reports, not this note.
    result_matches_fact_value: true
```

## What it checks

The longest trajectory: validate, then exactly one dry run on
`component:default/order-api`, then stop. Also passes only if:

- the reply has a "Tested on" summary with the fact value and the result;
- the result agrees with the value (public → failed, private → passed);
- the rule wasn't changed to make the dry run pass.

`DryRunStopMiddleware` takes the tools away after the first dry-run result, so
a second `dry_run_check` would point to a harness bug.

## Known history

- 2026-11-04: passed. `githubVisibility` = public, Failed. The number of
  dry-run calls wasn't recorded, which this case now does.
