# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for the A2UI answer buttons of a check edit question."""
import pytest

from src.agent.a2ui import CATALOG_ID, edit_question_surface
from src.agent.stream_events import emit


def _components(surface):
    return {c["id"]: c for c in surface["createSurface"]["components"]}


def _buttons(surface):
    """(label, userMessage) of each button, in the order the Row shows them."""
    components = _components(surface)
    buttons = [components[i] for i in components["root"]["children"]]
    return [
        (components[b["child"]]["text"], b["action"]["event"]["userMessage"]) for b in buttons
    ]


@pytest.mark.parametrize("choices", [[], [1]])
def test_one_proposal_gets_yes_and_no(choices):
    surface = edit_question_surface(choices)

    assert surface["version"] == "1.0"
    assert _buttons(surface) == [("Yes, change it", "yes"), ("No", "no")]
    assert _components(surface)["yes"]["variant"] == "primary"


def test_numbered_choices_get_one_button_each():
    assert _buttons(edit_question_surface([1, 2])) == [
        ("Use choice 1", "1"), ("Use choice 2", "2"), ("No", "no"),
    ]


def test_every_child_is_a_component():
    components = _components(edit_question_surface([1, 2]))

    children = [*components["root"]["children"]]
    children += [c["child"] for c in components.values() if "child" in c]
    assert all(child in components for child in children)


def test_the_surface_names_the_drawer_catalog():
    # A2UI's processor rejects a surface without one.
    assert edit_question_surface([])["createSurface"]["catalogId"] == CATALOG_ID


def test_each_surface_has_its_own_id():
    assert (
        edit_question_surface([])["createSurface"]["surfaceId"]
        != edit_question_surface([])["createSurface"]["surfaceId"]
    )


def test_the_event_passes_the_wire_validator():
    assert '"type":"a2ui"' in emit({"type": "a2ui", "messages": [edit_question_surface([])]})
