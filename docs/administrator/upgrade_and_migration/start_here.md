---
sidebar_position: 0
title: Migration Guide
sidebar_label: Start Here
slug: /migration_overview
sidebar_custom_props: {
  categoryIcon: LucideBookOpen
}
---

# Migration Guide

Use this page to identify the correct path, prepare a recoverable backup, and then open the procedure for your task.

:::warning Database migration is mandatory
Database migration prepares existing data for the target release. It is required even when startup runs it automatically; skipping it can prevent the new version from using existing data correctly.

Do not skip, disable, or interrupt migration. At each required checkpoint, start the target release and confirm successful migration in the application logs before proceeding to the next version or resuming data-writing tasks. Changing image tags or copying persistent volumes alone does not perform this work.
:::

:::danger Mandatory and irreversible v0.x to v1.x upgrade
Every `v0.x` deployment must successfully start and pass verification on `v0.27.2`, and must then be upgraded to `v1.0.0-rc1`. Do not skip either version or upgrade directly from `v0.x` to a later `v1.x` release.

The `v0.27.2` to `v1.0.0-rc1` migration is irreversible. Before starting it, stop all data-writing tasks and create a complete, verified `v0.27.2` recovery point. If migration fails, do not retry against the partially migrated data; restore the complete recovery point before trying again.

The Go backend no longer binds tag files to dedicated datasets. Tag datasets created by the Python backend are not valid after this migration; plan to reconfigure their tag files after the upgrade. See [Upgrade from v0.x to v1.x](./upgrade_from_v0_to_v1.md#3-upgrade-from-v0272-to-v100-rc1) for details.
:::

:::note Command assumptions
The commands run from the repository root, use the `docker` Compose project, and specify `docker/docker-compose.yml`. Docker Compose therefore loads `docker/.env` automatically. If your files use a different layout, adjust the commands by following the [Docker Compose environment-file rules](https://docs.docker.com/compose/how-tos/environment-variables/variable-interpolation/).
:::

## 1. Document map: choose your task

| Current version | Goal | Follow these guides |
|-----------------|------|---------------------|
| `v0.x` | Back up, restore, or move the deployment to another host | [Backup and Restore (v0.x)](./backup_and_restore_v0.md) |
| `v0.x` | Upgrade to the current latest version | Create and verify an upgrade recovery point by following [Backup and Restore (v0.x)](./backup_and_restore_v0.md), then follow [Upgrade from v0.x to v1.x](./upgrade_from_v0_to_v1.md) |
| `v1.0.0-rc1` or later | Back up, restore, or move the deployment to another host | [Backup and Restore (v1.x)](./backup_and_restore_v1.md) |
| `v1.0.0-rc1` or later | Upgrade to a later release | First complete [Backup and Restore (v1.x)](./backup_and_restore_v1.md), then follow [Upgrade from v1.x to later releases](./upgrade_from_v1_to_later_releases.md) |

## 2. Standard upgrade route from v0.x

Use this route for all v0.x upgrades:

```text
v0.20.0 -> v0.22.1 -> v0.25.6 -> v0.26.4 -> v0.27.2 -> v1.0.0-rc1 -> latest v1.x release
```

The key checkpoints are:

| Checkpoint | Why it is included |
|------------|--------------------|
| [`v0.22.1`](./upgrade_from_v0_to_v1.md#21-v0221) | Handles the bundled embedding model transition. |
| [`v0.25.6`](./upgrade_from_v0_to_v1.md#22-v0256) | Required compatibility checkpoint before the model-provider migration. |
| [`v0.26.4`](./upgrade_from_v0_to_v1.md#23-v0264) | Runs and verifies the base model-provider migration. |
| [`v0.27.2`](./upgrade_from_v0_to_v1.md#24-v0272) | Completes the required v0.x migration work. |
| [`v1.0.0-rc1`](./upgrade_from_v0_to_v1.md#3-upgrade-from-v0272-to-v100-rc1) | Mandatory, irreversible boundary between v0.x and v1.x. |

Start with the first checkpoint that is newer than your current version. Never downgrade to an earlier checkpoint or start an older RAGFlow version against data already used by a newer version.

If the current deployment is older than `v0.20.0`, first upgrade it to `v0.20.0` using the files supplied with that release. Agents created before `v0.20.0` are incompatible with `v0.20.0` and later; retain their definitions only as a reference, then rebuild and test them after reaching `v0.20.0`.

## 3. Prepare before changing versions

1. Record the current RAGFlow version, enabled services, whether Elasticsearch or Infinity is used, storage backend, and custom-mounted files.
2. Stop document imports, parsing jobs, Agents, synchronization, and other data-writing tasks.
3. Back up the configuration and every persistent volume from the same stopped deployment.
4. Restore the backup in a separate test environment and verify that the restored version can start and retrieve existing documents.
5. Keep the original backup unchanged until that version has passed acceptance testing.

Use a separate test host so the test deployment cannot connect to production volumes or data stores.

## 4. Complete the migration safely

For a version upgrade, start every required checkpoint in the route and check the application logs to confirm that its database migration has completed successfully. Keep data-writing tasks stopped until migration succeeds.

After migration succeeds at each checkpoint, verify sign-in, existing files, retrieval, a new document upload and parse, model configuration, and a representative Agent run. Continue to the next version or resume normal data-writing tasks only after the current checkpoint passes these checks.

The `v0.27.2` to `v1.0.0-rc1` migration is irreversible. If it fails, stop `v1.0.0-rc1` and restore the application version, configuration, and all persistent data from the same `v0.27.2` recovery point. Do not retry against partially migrated data.
