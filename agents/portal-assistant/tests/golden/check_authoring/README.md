# Golden cases: check authoring

A golden dataset for the `check_authoring` chat: for each case, the user's
request, the tool calls the agent is expected to make (its **trajectory**) and
the expected answer. A run passes when the actual tool calls and answer match
the case.

The agent is probabilistic: the same request can take a different path on a
different run. So each case is run several times in fresh chats, and the result
is a **pass rate**, not a single pass.

There is no eval runner yet, so cases are run by hand in the portal and the
results are recorded in `results/`. The cases are written so a runner can read
them later without changes (see "Running in a pipeline later").

## Layout

| Path | Holds |
|---|---|
| `cases/<id>.md` | One case: a YAML block with the request, expected tool calls and expected answer, then notes |
| `results/<date>.md` | One manual run of a set of cases: actual tool calls, pass/fail per run, pass rate per case |

## Expected trajectories

The prompt (`src/templates/prompts/perch_prompt.j2`) and the harness give each
kind of request one expected path. The agent can only call the tools in the
`check_authoring` allowlist (`src/agent/builder.py`): `list_checks`, `get_check`,
`list_fact_schemas`, `get_entity_facts`, `dry_run_check`, `validate_check`.

| Request | Expected tool calls | Enforced by |
|---|---|---|
| New check, no component named | `validate_check` (up to 3 if the rule needs fixing) | Prompt |
| New check, "test it on `<component>`" | `validate_check`, then one `dry_run_check`; at most one `get_entity_facts` before the dry run | Prompt; `DryRunStopMiddleware` removes the tools after a dry-run result |
| No fact measures the request | None | Prompt |
| Request too vague to pick a fact or value | None | Prompt |
| A question, not a check ("which facts can I use?") | None | Prompt; no confirm card for a rule that tests no fact (`confirm_card.py`) |
| Edit, Step 1 (confirm the change) | None | Prompt |
| Edit, Step 2 (after the user confirms) | `validate_check`; `dry_run_check` only if the user named a component | Prompt |

`list_fact_schemas` is never expected: the portal forwards the available facts
with the chat, and the prompt says not to call it then. `get_check` is only
expected when an edit chat arrives without the current rule.

The confirm card calls `get_check` and `validate_check` itself, from
`src/agent/confirm_card.py`, outside the agent loop. Those calls are not the
agent's trajectory and don't appear in the log lines used below.

## Limitation: the logs don't record tool arguments

The actual trajectory comes from the agent's log. `LoggingMiddleware`
(`src/agent/middleware/logging.py`) writes one line per tool call with the
tool's **name**, its number in the run, how long it took and the size of the
result:

```text
Tool 'dry_run_check' (#2) took 1.12s, result: 640 chars
```

It does **not** write the tool's arguments or its result.

| Can be checked from the log | Can't be checked from the log |
|---|---|
| Which tools were called | Which `entityRef` `dry_run_check` or `get_entity_facts` used |
| How many times each was called | Which rule and `factIds` `validate_check` was given |
| The order of the calls | Whether a repeated call had the same or different arguments |
| | What each tool returned (e.g. `valid: false` and its problems) |

So trajectory grading here is by **tool name, count and order only**. The
arguments are checked indirectly, from what the user sees:

- the dry-run entity and result from the reply's "Tested on" summary;
- the final rule, retriever and "Rule is valid" from the confirm card.

These show the end result, not the arguments of each call. In particular, the
card's "Rule is valid" comes from the card's own `validate_check` call, not from
the agent's. A wrong argument that the agent later corrected is invisible.

Closing this gap needs the arguments and results recorded per call, either in
the log or through tracing (task 7 of the testing plan). Until then, a case
can't require specific arguments.

## Case format

Each case file starts with a YAML block:

```yaml
id: L1-private                 # <level>-<slug>; E = edit
source: manual test 1 (2026-11-04)
level: 1                       # 1 simple, 2 reversed wording, 3 numbers,
                               # 4 several conditions, 5 tricky, E edit
runs: 5                        # fresh chats per manual run
min_pass: 5                    # runs that must pass for the case to pass
setup:
  launcher: create             # create = "Create with AI", edit = "Edit with AI"
  seed_check: null             # edit cases: the saved check to open (see below)
turns:
  - user: "Repositories must be private"
    expect: draft              # draft | step1 | step2 | decline | clarify | answer
    card: create               # create | update | none
    tools:
      required: [validate_check]
      allowed: []              # any tool not in required or allowed fails the run
      max: {validate_check: 3}
      order: []                # optional: tools that must appear in this order
answer:
  fact_ids: [githubRepositoryFactRetriever]
  reference_rule: '{"all":[{"fact":"githubVisibility","operator":"equal","value":"private"}]}'
  outcomes:                    # graded by meaning, not by matching the JSON
    - {facts: {githubVisibility: private}, pass: true}
    - {facts: {githubVisibility: public}, pass: false}
  category: Security           # should: noted, doesn't fail the run
  tier: Bronze                 # should
```

`expect` values:

| Value | The reply |
|---|---|
| `draft` | A new check: Name, Description, retriever, category, tier and the rule |
| `step1` | An edit's confirmation: what the rule checks now, the proposed change, a question. No rule block, no card |
| `step2` | An edit's new rule with "Suggested related changes" |
| `decline` | Says no fact measures the request, names related real facts, drafts nothing |
| `clarify` | Asks which settings or values the user means, drafts nothing |
| `answer` | Answers the user's question in a reply card: no Name, Description, retriever or rule, drafts nothing |

Optional `answer` field, for cases where the user names a component to test on:

```yaml
answer:
  dry_run:
    entity_ref: component:default/order-api   # the entity the dry run must use
    result_matches_fact_value: true           # the reported result must agree
                                              # with the reported fact value
```

The fact value comes from live data and can change, so a case never fixes the
expected pass or fail of a dry run.

## Running a case by hand

### Once, before the first run

- Start Backstage (`backstage-plugins-mevan`, Node 22) and the portal assistant
  with its log going to a file, e.g. `eval-logs/run.log`.
- For edit cases, create the case's `seed_check` as a draft with **Create →
  Manual**, using exactly the name, description, How to pass, retriever and rule
  in the case. Never save over it during a run, or the next run starts from a
  different check.

### Each run

1. In a second terminal, start watching the log before you send anything:

   ```sh
   tail -n0 -f eval-logs/run.log | grep --line-buffered -E "Tool '|Editing check"
   ```

   Each tool the agent calls prints one line, e.g.
   `Tool 'validate_check' (#1) took 0.41s, result: 812 chars`.
2. Open a **new chat** from the launcher in `setup.launcher` (for edit cases,
   from the seed check's edit screen).
3. Send turn 1. When the reply has finished, copy the tool lines printed since
   you sent it, then press Enter in the log terminal to mark the end of the turn.
4. Send the next turn, if any, and copy its tool lines the same way.
5. Copy the final rule from the card (or the reply), and note the card's
   retriever, category, tier and "Rule is valid". Don't click Save.

## Grading a run

A run passes only if every check below passes.

1. **Trajectory** (tool names only, see the limitation above), for each turn:
   - every tool in `required` was called;
   - no tool outside `required` and `allowed` was called;
   - no tool was called more often than `max`;
   - the tools in `order`, if any, appeared in that order.
2. **Reply shape:** the reply matches `expect`, and the card appears only on
   turns where `card` is not `none`.
3. **Rule meaning:** for every row in `outcomes`, the rule gives the expected
   pass or fail for those fact values. `in ["a","b"]` and an `any` of two
   `equal`s both pass; `equal ["a","b"]` fails every value and fails the run.
4. **Retriever:** the card's retriever is in `fact_ids`, and "Rule is valid" is
   shown.
5. **Text:** the Name and Description state the same values and numbers as the
   rule. An edit card suggests no How to pass text; the saved one is kept.
6. **Dry run** (only when `answer.dry_run` is set): the reply's "Tested on"
   summary names `entity_ref`, shows the fact value and the result, and the
   result agrees with that value. The rule wasn't changed to make it pass.

`category` and `tier` are "should": write down a mismatch, but it doesn't fail
the run.

A case passes when at least `min_pass` of its `runs` pass. The delivery bar for
now is every run passing (5 of 5).

## Recording results

Create `results/<YYYY-MM-DD>.md` for each manual run of the cases:

```md
# Golden case results: <YYYY-MM-DD>

Commits: openchoreo `<sha>`, backstage-plugins `<sha>`. Agent model: `<model id>`.
Tester: <name>.

## Summary

| Case | Passed | Verdict |
|---|---|---|
| L1-private | 5 / 5 | ✅ |

## L1-private

| Run | T1 tools | T2 tools | Trajectory | Final rule | Outcomes | Retriever / category / tier | Text | Pass | Notes |
|---|---|---|---|---|---|---|---|---|---|
| 1 | `validate_check` | – | ✅ | `githubVisibility equal "private"` | ✅ | `githubRepositoryFactRetriever` / Security / Bronze | ✅ | ✅ | |
```

Write down every failing run, with what was wrong, in the "Notes" column or
below the case's table.

## Running in a pipeline later

The YAML blocks are the input a runner needs. To grade without a person, a
runner would:

1. post each turn to the agent's chat endpoint with a `check_authoring` scope
   built from `setup`;
2. read the tool calls, with their arguments, from the agent's messages or from
   structured tool-call logs, so cases can also require specific arguments;
3. take the rule from the card event and run `outcomes` through json-rules-engine;
4. repeat `runs` times and compare the pass count with `min_pass`.
