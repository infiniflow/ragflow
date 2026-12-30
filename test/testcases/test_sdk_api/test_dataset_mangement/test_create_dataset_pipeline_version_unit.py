"""create_dataset validates pipeline_version_id like parser/pipeline ids."""

import pytest

from ragflow_sdk import RAGFlow

PIPELINE_ID = "a" * 32


class RecordingRAGFlow(RAGFlow):
    def __init__(self):
        super().__init__("test-key", "http://127.0.0.1:9380")
        self.calls = []

    def post(self, path, json=None, stream=False):
        self.calls.append((path, json))

        class _Response:
            @staticmethod
            def json():
                return {"code": 0, "data": {"id": "ds1", "name": "ds"}}

        return _Response()


@pytest.mark.parametrize(
    "kwargs",
    [
        {"parse_type": 2, "pipeline_id": PIPELINE_ID},
        {"parse_type": 2, "pipeline_id": PIPELINE_ID, "pipeline_version_id": ""},
        {"parse_type": 2, "pipeline_id": PIPELINE_ID, "pipeline_version_id": "   "},
        {"parse_type": 1, "parser_id": "general", "pipeline_version_id": "v1"},
    ],
)
def test_create_dataset_rejects_invalid_pipeline_version_id(kwargs):
    rag = RecordingRAGFlow()
    with pytest.raises(ValueError, match="pipeline_version_id"):
        rag.create_dataset(name="ds", **kwargs)
    assert rag.calls == []


def test_create_dataset_sends_stripped_pipeline_version_id():
    rag = RecordingRAGFlow()
    rag.create_dataset(name="ds", parse_type=2, pipeline_id=PIPELINE_ID, pipeline_version_id="  v1  ")
    assert rag.calls[0][1]["pipeline_version_id"] == "v1"


def test_create_dataset_rejects_non_string_pipeline_version_id():
    rag = RecordingRAGFlow()
    # Exercise the runtime guard used when beartype is unavailable.
    create_dataset = getattr(RAGFlow.create_dataset, "__wrapped__", RAGFlow.create_dataset)
    with pytest.raises(ValueError, match="pipeline_version_id must be a string"):
        create_dataset(rag, name="ds", parse_type=2, pipeline_id=PIPELINE_ID, pipeline_version_id=123)
    assert rag.calls == []
