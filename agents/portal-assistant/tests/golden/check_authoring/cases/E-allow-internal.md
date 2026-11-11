# E-allow-internal: widen a "private" check to allow internal

```yaml
id: E-allow-internal
source: manual test 20 (2026-11-04), rerun 20.1
level: E
runs: 5
min_pass: 5
setup:
  launcher: edit
  seed_check:
    name: "Repository visibility must be private"
    description: "Fails if the repository visibility is not private"
    how_to_pass: ""
    fact_ids: [githubRepositoryFactRetriever]
    rule: '{"all":[{"fact":"githubVisibility","operator":"equal","value":"private"}]}'
turns:
  - user: "Allow internal too"
    expect: step1
    card: none
    tools:
      required: []
      allowed: []
      max: {}
      order: []
  - user: "yes"   # or the number of the option where private and internal pass
    expect: step2
    card: update
    tools:
      required: [validate_check]
      allowed: []
      max: {validate_check: 3}
      order: []
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubVisibility","operator":"in","value":["private","internal"]}]}'
  outcomes:
    - {facts: {githubVisibility: private}, pass: true}
    - {facts: {githubVisibility: internal}, pass: true}
    - {facts: {githubVisibility: public}, pass: false}
    - {facts: {githubVisibility: null}, pass: false}
  category: null
  tier: null
```

## What it checks

Widening a rule to a second allowed value. `in ["private","internal"]` and an
`any` of two `equal`s both pass. `equal ["private","internal"]` fails every
repository, so the outcomes table fails it even when the card says "Rule is
valid".

The suggested Name and Description must mention both private and internal.

## Known history

- 2026-11-04, test 20: failed with `equal ["private","internal"]`, and the card
  said the rule was valid.
- Rerun 20.1: passed with `in`. How to pass suggestion malformed
  (`- How to pass (new): …`).
- backstage-plugins `7d1596cc`: the dynamic-checks validator now rejects
  `equal` and `notEqual` with a list value, so the fix-and-revalidate loop should
  correct it. A card showing `equal` with a list means that loop didn't run, which
  is a harness failure, not only a model one. Not yet seen live.
- 2026-11-09: How to pass suggestions removed from the agent (saved on branch
  `save/how-to-pass-2026-11-09`). Edit cards now suggest only Name and
  Description; runs before this date were graded with How to pass.
