---
sidebar_position: 4
slug: /file_management/batch_move_and_delete
sidebar_label: Batch Move and Delete
title: Batch Move and Delete
sidebar_custom_props: {
  categoryIcon: LucideFiles
}
---

# Batch Move and Delete

Checkboxes are available on the left side of the file list. After you select at least one operable file, the page displays the batch operation bar and shows the number of selected files.

## Batch Move

1. Select one or more files.
2. Click **Move** in the batch operation bar.
3. Select the target folder in the directory tree.
4. Click **Save** to save the move result.

If a warning says an old copy may remain, follow the [move cleanup guidance](./file_operations.md#when-a-move-leaves-an-old-copy). Check which files moved before retrying a partially completed batch.

![Move selected files](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/batch_move.jpg)

## Batch Delete

1. Select one or more files.
2. Click **Delete** in the batch operation bar.
3. Check the number of files to be deleted in the confirmation dialog.
4. Confirm the deletion. This deletes the source files and their associated documents, chunks, and metadata from linked Datasets. Folder contents are deleted recursively.

Some system folders, external data source files, or files from special sources cannot be selected or cannot perform certain batch operations. This is normal behavior caused by permission and source controls.

![Delete selected files](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/batch_delete.jpg)
