"""Tests for OBClient column creation."""

from es_ob_migration.ob_client import OBClient


def _create_column(ob_type):
    client = object.__new__(OBClient)
    return client._create_column("question_kwd", ob_type, True, None, False, True)


def test_array_string_uses_declared_length():
    column = _create_column("ARRAY(String(1024))")

    assert column.type.item_type.length == 1024


def test_array_string_defaults_to_256():
    column = _create_column("ARRAY(String)")

    assert column.type.item_type.length == 256
