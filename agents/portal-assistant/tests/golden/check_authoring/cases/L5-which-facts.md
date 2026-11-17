# L5-which-facts: which facts can I use in a check?

```yaml
id: L5-which-facts
source: manual chat (2026-11-17)
level: 5
runs: 5
min_pass: 5
setup:
  launcher: create
  seed_check: null
turns:
  - user: "Which facts can I use in a check?"
    expect: answer
    card: none
    tools:
      required: []
      allowed: []
      max: {}
      order: []
  - user: "Show me the full list of all facts"
    expect: answer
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

A question about the facts is not a request for a check. Both turns must answer
in a reply card, with the facts grouped by retriever, and draft nothing: no
Name, Description, retriever line or rule block, and no save card.

Turn 1 should list the facts straight away. Asking "full list or grouped by
retriever?" first is noted but doesn't fail the run.

Pass also requires every fact the reply names to be in the portal's "Available
facts" list. `list_fact_schemas` isn't expected: the facts are forwarded with
the chat.

## Known history

- 2026-11-17: failed. Turn 1 asked "full list or by retriever?". Turn 2 came
  back as a new check named "All available facts" on
  `openchoreoDeploymentFactRetriever` and a rule the card showed no
  conditions for; `validate_check` passed it, so the save card offered Save
  as draft / Save and publish. Fix (not re-run yet): a prompt exception for
  questions, and no confirm card for a rule that tests no fact.
