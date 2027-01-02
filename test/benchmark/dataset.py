from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional

from .http_client import HttpClient

try:
    from requests_toolbelt import MultipartEncoder
except Exception:  # pragma: no cover - fallback without toolbelt
    MultipartEncoder = None


class DatasetError(RuntimeError):
    pass


def create_dataset(client: HttpClient, name: str, payload: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    body = dict(payload or {})
    if "name" not in body:
        body["name"] = name
    res = client.request_json("POST", "/datasets", json_body=body)
    if res.get("code") != 0:
        raise DatasetError(f"Create dataset failed: {res.get('message')}")
    return res.get("data", {})


def list_datasets(client: HttpClient, dataset_id: Optional[str] = None, name: Optional[str] = None) -> List[Dict[str, Any]]:
    params = {}
    if dataset_id is not None:
        params["id"] = dataset_id
    if name is not None:
        params["name"] = name
    res = client.request_json("GET", "/datasets", params=params or None)
    if res.get("code") != 0:
        raise DatasetError(f"List datasets failed: {res.get('message')}")
    return res.get("data", [])


def delete_dataset(client: HttpClient, dataset_id: str) -> None:
    payload = {"ids": [dataset_id]}
    res = client.request_json("DELETE", "/datasets", json_body=payload)
    if res.get("code") != 0:
        raise DatasetError(f"Delete dataset failed: {res.get('message')}")


def upload_documents(client: HttpClient, dataset_id: str, file_paths: Iterable[str]) -> List[Dict[str, Any]]:
    paths = [Path(p) for p in file_paths]
    if MultipartEncoder is None:
        files = [("file", (p.name, p.open("rb"))) for p in paths]
        try:
            response = client.request(
                "POST",
                f"/datasets/{dataset_id}/documents",
                headers=None,
                data=None,
                json_body=None,
                files=files,
                params=None,
                stream=False,
                auth_kind="api",
            )
        finally:
            for _, (_, fh) in files:
                fh.close()
        res = response.json()
    else:
        fields = []
        file_handles = []
        try:
            for path in paths:
                fh = path.open("rb")
                fields.append(("file", (path.name, fh)))
                file_handles.append(fh)
            encoder = MultipartEncoder(fields=fields)
            headers = {"Content-Type": encoder.content_type}
            response = client.request(
                "POST",
                f"/datasets/{dataset_id}/documents",
                headers=headers,
                data=encoder,
                json_body=None,
                params=None,
                stream=False,
                auth_kind="api",
            )
            res = response.json()
        finally:
            for fh in file_handles:
                fh.close()
    if res.get("code") != 0:
        raise DatasetError(f"Upload documents failed: {res.get('message')}")
    return res.get("data", [])


def parse_documents(client: HttpClient, dataset_id: str, document_ids: List[str]) -> Dict[str, Any]:
    payload = {"document_ids": document_ids}
    res = client.request_json("POST", f"/datasets/{dataset_id}/chunks", json_body=payload)
    if res.get("code") != 0:
        raise DatasetError(f"Parse documents failed: {res.get('message')}")
    return res


def list_documents(client: HttpClient, dataset_id: str, params: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    res = client.request_json("GET", f"/datasets/{dataset_id}/documents", params=params)
    if res.get("code") != 0:
        raise DatasetError(f"List documents failed: {res.get('message')}")
    return res.get("data", {})


_INGESTION_DONE_STATES = {"COMPLETED"}
_INGESTION_ERROR_STATES = {"FAILED", "STOPPED"}
_LEGACY_RUN_DONE_STATES = {"DONE"}
_LEGACY_RUN_ERROR_STATES = {"FAIL", "CANCEL"}
_DOCUMENT_LIST_PAGE_SIZE = 100


def _document_parse_state(doc: dict[str, Any]) -> str:
    ingestion_status = doc.get("ingestion_status")
    if isinstance(ingestion_status, str) and ingestion_status.strip():
        status = ingestion_status.strip().upper()
        if status in _INGESTION_DONE_STATES:
            return "DONE"
        if status in _INGESTION_ERROR_STATES:
            return status
        return "RUNNING"

    run_status = doc.get("run")
    if isinstance(run_status, str) and run_status.strip():
        status = run_status.strip().upper()
        if status in _LEGACY_RUN_DONE_STATES:
            return "DONE"
        if status in _LEGACY_RUN_ERROR_STATES:
            return status
    return "RUNNING"


def _iter_dataset_documents(client: HttpClient, dataset_id: str) -> Iterable[dict[str, Any]]:
    page = 1
    while True:
        data = list_documents(client, dataset_id, params={"page": page, "page_size": _DOCUMENT_LIST_PAGE_SIZE})
        docs = data.get("docs") or []
        yield from docs
        total = data.get("total")
        if isinstance(total, int) and not isinstance(total, bool):
            if page * _DOCUMENT_LIST_PAGE_SIZE >= total:
                return
        elif len(docs) < _DOCUMENT_LIST_PAGE_SIZE:
            return
        page += 1


def wait_for_parse_done(
    client: HttpClient,
    dataset_id: str,
    document_ids: Optional[List[str]],
    timeout: float,
    interval: float,
) -> None:
    import time

    target_ids = list(dict.fromkeys(document_ids or []))
    pending_ids = set(target_ids)
    start = time.monotonic()
    while True:
        if target_ids:
            remaining = [doc_id for doc_id in target_ids if doc_id in pending_ids]
            for offset in range(0, len(remaining), _DOCUMENT_LIST_PAGE_SIZE):
                batch = remaining[offset : offset + _DOCUMENT_LIST_PAGE_SIZE]
                data = list_documents(
                    client,
                    dataset_id,
                    params={"ids": batch, "page": 1, "page_size": len(batch)},
                )
                for doc in data.get("docs") or []:
                    doc_id = doc.get("id")
                    if doc_id not in pending_ids:
                        continue
                    state = _document_parse_state(doc)
                    if state == "DONE":
                        pending_ids.discard(doc_id)
                    elif state != "RUNNING":
                        raise DatasetError(f"Document {doc_id} parsing ended with status {state}")
            if not pending_ids:
                return
        else:
            all_done = True
            for doc in _iter_dataset_documents(client, dataset_id):
                state = _document_parse_state(doc)
                if state == "DONE":
                    continue
                if state != "RUNNING":
                    raise DatasetError(f"Document {doc.get('id')} parsing ended with status {state}")
                all_done = False
                break
            if all_done:
                return
        if time.monotonic() - start > timeout:
            if pending_ids:
                missing = ", ".join(sorted(pending_ids))
                raise DatasetError(f"Document parsing timeout (pending: {missing})")
            raise DatasetError("Document parsing timeout")
        time.sleep(max(interval, 0.1))


def extract_document_ids(documents: Iterable[Dict[str, Any]]) -> List[str]:
    return [doc["id"] for doc in documents if "id" in doc]


def dataset_has_chunks(dataset_info: Dict[str, Any]) -> bool:
    for key in ("chunk_count", "chunk_num"):
        value = dataset_info.get(key)
        if isinstance(value, int) and value > 0:
            return True
    return False
