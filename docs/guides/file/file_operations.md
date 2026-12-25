---
sidebar_position: 2
slug: /file_management/file_operations
sidebar_label: File Operations
title: File Operations
sidebar_custom_props: {
  categoryIcon: LucideFileCog
}
---

# File Operations

After you hover over a file row, the **Operations** column displays the available operation buttons. The available operations for folders and regular files are slightly different. For files from external data sources, some operations, such as moving, renaming, or deleting, may be restricted by the data source permissions.

![File operations](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/file_operations.jpg)

**Add to Dataset**: Applies to files. Associates the file with one or more Datasets, allowing the Dataset to use the file as a data source.

**Move**: Applies to files or folders. After selecting a target folder and saving, the system moves the selected item to the target directory.

**Rename**: Applies to files or folders. When renaming, it is recommended to retain information that identifies the file format and source to avoid name confusion within the same directory.

**Download**: Applies to files. Downloads the original file. Folder rows usually do not provide a download button.

**Preview or View**: Applies to previewable files. Some document types display a view entry, allowing you to open or preview the file content within the page.

**Delete**: Deletes the source file and its associated documents, chunks, and metadata from linked Datasets. Deleting a folder also deletes its contents. Check the linked Datasets before confirming.

To remove a document from one Dataset only, delete it from that Dataset's **Files** page instead.

## When a move leaves an old copy

If File Manager warns that an old copy may remain, the move succeeded. Keep the file at its destination and contact your storage administrator. Deleting the moved file won't clean up an old copy. In a batch, an earlier file can move successfully even if a later file fails. Refresh the file list before retrying.

### For storage administrators

**Never delete an object by key based on a cleanup marker or log.** An upload can reuse the key after the service removes the old object, even between a reference check and a manual delete. The service holds a folder lock through its own retries. A storage console operates outside that lock.

Use the Kvrocks marker (`file-move-source-cleanup:` followed by a random ID) only to investigate. Its bucket and key digest identify a location that different object versions can share. Markers expire after 24 hours. A marker can survive a rollback or successful cleanup and may be missing if the write failed.

1. Obtain exclusive maintenance access before verification. Block new changes and drain in-flight writes, cleanup and retries across all service instances and other clients of the affected storage and metadata. Keep that exclusion in place through any removal and its confirmation.
2. Use independent storage history to identify the exact old version and verify the move outcome. Recheck all live references to the bucket and key against current metadata, including when the source folder is gone.
3. Only remove the verified, unreferenced old version using a version-specific operation. If you cannot guarantee exclusive access, prove the version, rule out live references or target that version, leave the object in place and escalate to the storage owner.

