"""Regression tests for benchmark dataset parse polling."""

from unittest.mock import Mock

import pytest

from test.benchmark.dataset import DatasetError, wait_for_parse_done
from test.benchmark.http_client import HttpClient


def _mock_client(responses):
    client = Mock(spec=HttpClient)
    client.request_json.side_effect = responses
    return client


def test_wait_for_parse_done_completes_on_go_ingestion_status(monkeypatch):
    monkeypatch.setattr("time.sleep", lambda _: None)
    client = _mock_client(
        [
            {"code": 0, "data": {"docs": [{"id": "doc-1", "ingestion_status": "RUNNING"}]}},
            {"code": 0, "data": {"docs": [{"id": "doc-1", "ingestion_status": "COMPLETED"}]}},
        ]
    )

    wait_for_parse_done(client, "ds-1", ["doc-1"], timeout=1.0, interval=0.0)

    assert client.request_json.call_count == 2
    first_call = client.request_json.call_args_list[0]
    assert first_call.args == ("GET", "/datasets/ds-1/documents")
    assert first_call.kwargs["params"]["ids"] == ["doc-1"]


def test_wait_for_parse_done_does_not_succeed_when_target_doc_missing(monkeypatch):
    clock = iter([0.0, 0.5, 2.0])
    monkeypatch.setattr("time.monotonic", lambda: next(clock))
    monkeypatch.setattr("time.sleep", lambda _: None)
    client = _mock_client(
        [
            {"code": 0, "data": {"docs": [{"id": "other-doc", "ingestion_status": "COMPLETED"}]}},
            {"code": 0, "data": {"docs": []}},
        ]
    )

    with pytest.raises(DatasetError, match="Document parsing timeout"):
        wait_for_parse_done(client, "ds-1", ["doc-1"], timeout=1.0, interval=0.0)


@pytest.mark.parametrize(
    ("doc", "expected_status"),
    [
        ({"id": "doc-1", "ingestion_status": "FAILED"}, "FAILED"),
        ({"id": "doc-1", "ingestion_status": "STOPPED"}, "STOPPED"),
        ({"id": "doc-1", "run": "FAIL"}, "FAIL"),
        ({"id": "doc-1", "run": "CANCEL"}, "CANCEL"),
    ],
)
def test_wait_for_parse_done_fails_fast_on_terminal_error(monkeypatch, doc, expected_status):
    sleep = Mock()
    monkeypatch.setattr("time.sleep", sleep)
    client = _mock_client([{"code": 0, "data": {"docs": [doc]}}])

    with pytest.raises(DatasetError, match=expected_status):
        wait_for_parse_done(client, "ds-1", ["doc-1"], timeout=10.0, interval=1.0)

    sleep.assert_not_called()


def test_wait_for_parse_done_keeps_polling_when_ingestion_status_non_terminal_even_if_legacy_run_done(monkeypatch):
    monkeypatch.setattr("time.sleep", lambda _: None)
    client = _mock_client(
        [
            {"code": 0, "data": {"docs": [{"id": "doc-1", "ingestion_status": "RUNNING", "run": "DONE"}]}},
            {"code": 0, "data": {"docs": [{"id": "doc-1", "ingestion_status": "COMPLETED", "run": "DONE"}]}},
        ]
    )

    wait_for_parse_done(client, "ds-1", ["doc-1"], timeout=1.0, interval=0.0)

    assert client.request_json.call_count == 2


def test_wait_for_parse_done_still_accepts_legacy_run_done_when_ingestion_status_absent(monkeypatch):
    monkeypatch.setattr("time.sleep", lambda _: None)
    client = _mock_client([{"code": 0, "data": {"docs": [{"id": "doc-1", "run": "DONE"}]}}])

    wait_for_parse_done(client, "ds-1", ["doc-1"], timeout=1.0, interval=0.0)

    assert client.request_json.call_count == 1


def test_wait_for_parse_done_queries_only_remaining_pending_ids(monkeypatch):
    monkeypatch.setattr("time.sleep", lambda _: None)
    client = _mock_client(
        [
            {
                "code": 0,
                "data": {
                    "docs": [
                        {"id": "doc-1", "ingestion_status": "COMPLETED"},
                        {"id": "doc-2", "ingestion_status": "RUNNING"},
                    ]
                },
            },
            {
                "code": 0,
                "data": {"docs": [{"id": "doc-2", "ingestion_status": "COMPLETED"}]},
            },
        ]
    )

    wait_for_parse_done(client, "ds-1", ["doc-1", "doc-2"], timeout=1.0, interval=0.0)

    assert client.request_json.call_args_list[0].kwargs["params"] == {"ids": ["doc-1", "doc-2"], "page": 1, "page_size": 2}
    assert client.request_json.call_args_list[1].kwargs["params"] == {"ids": ["doc-2"], "page": 1, "page_size": 1}


def test_wait_for_parse_done_paginates_when_document_ids_omitted(monkeypatch):
    monkeypatch.setattr("time.sleep", lambda _: None)
    client = _mock_client(
        [
            {"code": 0, "data": {"docs": [{"id": "doc-1", "ingestion_status": "COMPLETED"}], "total": 101}},
            {"code": 0, "data": {"docs": [{"id": "doc-101", "ingestion_status": "RUNNING"}], "total": 101}},
            {"code": 0, "data": {"docs": [{"id": "doc-1", "ingestion_status": "COMPLETED"}], "total": 101}},
            {"code": 0, "data": {"docs": [{"id": "doc-101", "ingestion_status": "COMPLETED"}], "total": 101}},
        ]
    )

    wait_for_parse_done(client, "ds-1", None, timeout=1.0, interval=0.0)

    assert [call.kwargs["params"]["page"] for call in client.request_json.call_args_list] == [1, 2, 1, 2]


def test_wait_for_parse_done_fails_fast_after_running_doc_when_document_ids_omitted(monkeypatch):
    sleep = Mock()
    monkeypatch.setattr("time.sleep", sleep)
    client = _mock_client(
        [
            {
                "code": 0,
                "data": {
                    "docs": [{"id": "doc-1", "ingestion_status": "RUNNING"}],
                    "total": 101,
                },
            },
            {
                "code": 0,
                "data": {
                    "docs": [{"id": "doc-101", "ingestion_status": "FAILED"}],
                    "total": 101,
                },
            },
        ]
    )

    with pytest.raises(DatasetError, match="Document doc-101 parsing ended with status FAILED"):
        wait_for_parse_done(client, "ds-1", None, timeout=10.0, interval=1.0)

    sleep.assert_not_called()
    assert [call.kwargs["params"]["page"] for call in client.request_json.call_args_list] == [1, 2]
