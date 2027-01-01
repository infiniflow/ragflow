"""Tests that batch insert failures are not reported as success (#20622)."""

from unittest.mock import MagicMock

from es_ob_migration.migrator import ESToOceanBaseMigrator


def _migrator(tmp_path, batches, insert_side_effect):
    es = MagicMock()
    es.health_check.return_value = {"status": "green"}
    es.get_index_mapping.return_value = {"mappings": {"properties": {}}}
    es.count_documents.return_value = sum(len(b) for b in batches)
    es.scroll_documents.return_value = iter(batches)
    ob = MagicMock()
    ob.health_check.return_value = True
    ob.get_version.return_value = "test"
    ob.table_exists.return_value = False
    ob.insert_batch.side_effect = insert_side_effect
    return ESToOceanBaseMigrator(es, ob, progress_dir=str(tmp_path))


def test_partial_failure_is_not_success_and_persists_failed_ids(tmp_path):
    batches = [[{"_id": "a"}], [{"_id": "b"}, {"_id": "c"}]]
    migrator = _migrator(tmp_path, batches, [1, RuntimeError("insert failed")])

    result = migrator.migrate("idx", "tbl", verify_after=False)

    assert result["success"] is False
    assert result["status"] == "partial"
    assert result["failed_documents"] == 2
    assert result["failed_batch_ids"] == ["b", "c"]
    loaded = migrator.progress_manager.load_progress("idx", "tbl")
    assert loaded.status == "partial"
    assert loaded.failed_batch_ids == ["b", "c"]
    assert migrator.progress_manager.can_resume("idx", "tbl") is True


def test_all_batches_failing_is_failed(tmp_path):
    migrator = _migrator(tmp_path, [[{"_id": "a"}]], RuntimeError("insert failed"))

    result = migrator.migrate("idx", "tbl", verify_after=False)

    assert result["success"] is False
    assert result["status"] == "failed"
    assert migrator.progress_manager.load_progress("idx", "tbl").status == "failed"


def test_successful_migration_still_succeeds(tmp_path):
    migrator = _migrator(tmp_path, [[{"_id": "a"}]], [1])

    result = migrator.migrate("idx", "tbl", verify_after=False)

    assert result["success"] is True
    assert result["status"] == "completed"
    assert result["failed_batch_ids"] == []


def _partial_migration(tmp_path):
    """Run a migration where docs b/c fail, leaving a resumable progress file."""
    batches = [[{"_id": "a"}], [{"_id": "b"}, {"_id": "c"}]]
    migrator = _migrator(tmp_path, batches, [1, RuntimeError("insert failed")])
    result = migrator.migrate("idx", "tbl", verify_after=False)
    assert result["status"] == "partial"
    assert result["failed_batch_ids"] == ["b", "c"]
    return batches


def test_resume_success_reconciles_saved_failures(tmp_path):
    batches = _partial_migration(tmp_path)

    # A fresh migrator instance, as in a new --resume invocation, where the
    # previously failed batch now inserts successfully.
    resumed = _migrator(tmp_path, batches, [1, 2])
    result = resumed.migrate("idx", "tbl", resume=True, verify_after=False)

    assert result["success"] is True
    assert result["status"] == "completed"
    assert result["failed_documents"] == 0
    assert result["failed_batch_ids"] == []
    loaded = resumed.progress_manager.load_progress("idx", "tbl")
    assert loaded.status == "completed"
    assert loaded.failed_documents == 0
    assert loaded.failed_batch_ids == []


def test_resume_reconciles_only_docs_that_now_succeed(tmp_path):
    _partial_migration(tmp_path)

    # On resume b succeeds but c fails again: only c remains failed.
    batches = [[{"_id": "a"}], [{"_id": "b"}], [{"_id": "c"}]]
    resumed = _migrator(tmp_path, batches, [1, 1, RuntimeError("insert failed")])
    result = resumed.migrate("idx", "tbl", resume=True, verify_after=False)

    assert result["success"] is False
    assert result["status"] == "partial"
    assert result["failed_documents"] == 1
    assert result["failed_batch_ids"] == ["c"]
    loaded = resumed.progress_manager.load_progress("idx", "tbl")
    assert loaded.failed_documents == 1
    assert loaded.failed_batch_ids == ["c"]


def test_resume_refailure_does_not_double_count_failures(tmp_path):
    batches = _partial_migration(tmp_path)

    resumed = _migrator(tmp_path, batches, [1, RuntimeError("insert failed")])
    result = resumed.migrate("idx", "tbl", resume=True, verify_after=False)

    assert result["success"] is False
    assert result["status"] == "partial"
    assert result["failed_documents"] == 2
    assert result["failed_batch_ids"] == ["b", "c"]


def test_resume_success_clears_duplicate_saved_failures(tmp_path):
    batches = _partial_migration(tmp_path)

    # Progress files written before reconciliation existed could record the
    # same failed documents once per attempt.
    seed = _migrator(tmp_path, batches, [1, 2])
    progress = seed.progress_manager.load_progress("idx", "tbl")
    progress.failed_batch_ids = ["b", "c", "b", "c"]
    progress.failed_documents = 4
    seed.progress_manager.save_progress(progress)

    result = seed.migrate("idx", "tbl", resume=True, verify_after=False)

    assert result["success"] is True
    assert result["status"] == "completed"
    assert result["failed_documents"] == 0
    assert result["failed_batch_ids"] == []


def test_cli_exits_nonzero_on_partial_migration(tmp_path, monkeypatch):
    from click.testing import CliRunner
    from es_ob_migration import cli

    fake = MagicMock()
    fake.migrate.return_value = {"success": False, "status": "partial"}
    monkeypatch.setattr(cli, "ESClient", MagicMock())
    monkeypatch.setattr(cli, "OBClient", MagicMock())
    monkeypatch.setattr(cli, "ESToOceanBaseMigrator", MagicMock(return_value=fake))

    result = CliRunner().invoke(
        cli.main, ["migrate", "-i", "idx", "-t", "tbl", "--progress-dir", str(tmp_path)]
    )
    assert result.exit_code == 1
