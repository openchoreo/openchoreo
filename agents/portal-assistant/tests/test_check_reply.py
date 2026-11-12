# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for reading the parts of an edit reply."""
import pytest

from src.agent.check_reply import parse_suggestions, strip_step_labels

_OLD = "Fails if the repository has not had a push in the last 30 days"
_NEW = "Fails if the repository has not had a push in the last 60 days"


@pytest.mark.parametrize("line", [
    pytest.param(f"- Description: `{_OLD}` → `{_NEW}`", id="arrow"),
    pytest.param(f"- Description: `{_OLD}` -> `{_NEW}`", id="ascii arrow"),
    pytest.param(f"- Description: `{_OLD}` → `{_NEW}`.", id="period after"),
    pytest.param(f"- Description: `{_OLD}` → **`{_NEW}`**", id="bold"),
    pytest.param(f"- Description: `{_OLD}` `{_NEW}`", id="no arrow"),
    pytest.param(f"- Description: `{_OLD}` ⟶ `{_NEW}`", id="long arrow"),
    pytest.param(f"- Description: `{_OLD}`→`{_NEW}`", id="no spaces"),
    pytest.param(f"- Description: `{_OLD}` => `{_NEW}`", id="fat arrow"),
    pytest.param(f"- Description: `{_OLD}` to `{_NEW}`", id="the word to"),
    pytest.param(f"- Description: `{_OLD}` → `{_NEW}`. (matches the rule)", id="note after"),
    pytest.param(f"- Description: `{_OLD}` → `{_NEW}` (was `30`)", id="note with backticks"),
    pytest.param(f"- **Description:** `{_OLD}` → `{_NEW}`", id="bold label"),
])
def test_the_suggested_text_is_read_however_the_line_is_written(line):
    assert parse_suggestions(line) == {"Description": (_OLD, _NEW)}


def test_a_single_backticked_text_is_the_suggestion():
    assert parse_suggestions(f"- Description: `{_NEW}`") == {"Description": (None, _NEW)}


def test_plain_text_still_works():
    assert parse_suggestions(f"- Description: {_OLD} → {_NEW}") == {"Description": (_OLD, _NEW)}


@pytest.mark.parametrize("line", [
    pytest.param("- Description: Fails if `githubVisibility` isn't private", id="backtick in plain text"),
    pytest.param(f"- Description: {_OLD} => {_NEW}", id="unknown arrow in plain text"),
])
def test_a_suggestion_that_cant_be_read_is_skipped(line, caplog):
    with caplog.at_level("WARNING"):
        assert parse_suggestions(line) == {}
    assert "Suggestion for Description skipped" in caplog.text


def test_name_and_description_together():
    tail = (
        "Suggested related changes:\n"
        "- Name: `Repository must have a recent push` `Repository must have a push within 60 days`\n"
        f"- Description: `{_OLD}` → `{_NEW}`\n"
    )
    assert parse_suggestions(tail) == {
        "Name": ("Repository must have a recent push", "Repository must have a push within 60 days"),
        "Description": (_OLD, _NEW),
    }


_QUESTION = "Proposed rule: `a` `equal` `true`. Shall I change it to that?"


@pytest.mark.parametrize("message", [
    pytest.param(f"{_QUESTION}\n\nStep 1 — confirm the change", id="at the end"),
    pytest.param(f"Step 1 — confirm the change\n\n{_QUESTION}", id="at the start"),
    pytest.param(f"{_QUESTION}\n\n**Step 1 - confirm the change**", id="bold"),
    pytest.param(f"#### Step 1 — confirm the change\n{_QUESTION}", id="heading"),
    pytest.param(f"Step 2 — the edited rule\n{_QUESTION}", id="step 2"),
])
def test_step_headings_are_dropped(message):
    assert strip_step_labels(message) == _QUESTION


def test_a_sentence_about_a_step_is_kept():
    message = "In step 1 you picked 3. Shall I change it to that?"
    assert strip_step_labels(message) == message
