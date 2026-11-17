# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for reading check authoring replies that draft no rule."""
import pytest

from src.agent.reply_view import Pick, notice_view

_SCOPE = {
    "case_type": "check_authoring",
    "available_fact_retrievers": [{"id": "githubRepositoryFactRetriever", "facts": [
        {"name": "githubHasCodeowners", "description": "Whether the evaluated branch has a "
         "CODEOWNERS file in .github/, the root or docs/"},
        {"name": "githubHasSecurityPolicy", "description": "Whether the evaluated branch has a "
         "SECURITY.md file in .github/, the root or docs/"},
        {"name": "githubVisibility", "description": "Repository visibility: public, private, "
         "or internal"},
    ]}],
}

# The reply from the 2026-11-13 live test, word for word.
_README = (
    "No available fact measures whether a README file exists, so I can't build this check yet. "
    "The closest facts are `githubHasCodeowners` (whether a CODEOWNERS file exists) and "
    "`githubHasSecurityPolicy` (whether a SECURITY.md file exists). Would you like a check on "
    "one of those instead, or do you mean a different condition (for example: must have a "
    "README, must have README in a specific path, or README must contain certain content)?"
)


def test_no_fact_reply_offers_the_close_facts_and_what_else_was_meant():
    view = notice_view(_README, _SCOPE)

    assert (view.tone, view.title) == ("warn", "Can't build this check yet")
    assert view.summary == "There's no fact for whether a README file exists."
    assert view.picks == [
        Pick("A CODEOWNERS file exists", "Make a check on this instead: a CODEOWNERS file exists"),
        Pick("A SECURITY.md file exists", "Make a check on this instead: a SECURITY.md file exists"),
    ]
    assert [c.label for c in view.chips] == [
        "Must have a README",
        "Must have README in a specific path",
        "README must contain certain content",
    ]
    assert view.chips[1].message == "I mean: must have README in a specific path"


def test_an_other_options_line_is_read_too():
    reply = (
        "No available fact measures README content, so I can't build this check yet.\n\n"
        "Other options: `Must have a README`, `README in docs/`"
    )

    assert [c.label for c in notice_view(reply, _SCOPE).chips] == [
        "Must have a README", "README in docs/",
    ]


def test_a_fact_that_does_not_exist_is_not_offered():
    reply = (
        "No available fact measures whether a README file exists, so I can't build this check "
        "yet. The closest facts are `githubHasReadme` (whether a README exists) and "
        "`githubHasCodeowners` (whether a CODEOWNERS file exists)."
    )

    assert [p.label for p in notice_view(reply, _SCOPE).picks] == ["A CODEOWNERS file exists"]


def test_no_retriever_for_the_kind():
    reply = (
        "No fact retriever collects `githubVisibility` for `API`, so I can't build this check. "
        "It can be checked on `Component`. Would you like a check on that instead?"
    )

    view = notice_view(reply, _SCOPE)

    assert view.title == "Can't check this for APIs"
    assert view.subtitle == "Repository visibility"
    assert "only collected for Components" in view.summary
    assert view.buttons == [
        Pick("Check Components instead", "Yes, check Components instead"),
        Pick("No", "No"),
    ]


def test_which_value_reply():
    reply = (
        "Did you mean it must be `private`, must not be `public`, or something else? "
        "`githubVisibility` can be `public`, `private` or `internal`."
    )

    view = notice_view(reply, _SCOPE)

    assert (view.tone, view.title, view.subtitle) == (
        "ask", "Which value should pass?", "Repository visibility",
    )
    assert view.summary == "Repository visibility can be public, private or internal."
    assert view.chips == [
        Pick("Must be private", "It must be private"),
        Pick("Must not be public", "It must not be public"),
    ]


@pytest.mark.parametrize("reply", [
    pytest.param("Name: Repo must be private\n\nRule …", id="a drafted check"),
    pytest.param("Shall I change it to that?", id="an edit question"),
    pytest.param(
        "No fact retriever collects `githubMadeUp` for `API`, so I can't build this check. "
        "It can be checked on `Component`.",
        id="an unknown fact",
    ),
])
def test_other_replies_get_no_notice(reply):
    assert notice_view(reply, _SCOPE) is None
