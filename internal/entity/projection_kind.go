//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package entity

// Projection kinds name the derived values a document row owns and the document
// engine keeps a copy of. A projection is written the other way round from a
// metadata edit: the engine is brought forward first, and the row (with the
// version that names the change) is committed afterwards. That order is what
// lets a failure be reported without any doubt: an error means the row never
// moved, so the caller's view of the dataset and the history both stay as they
// were.
const (
	// ProjectionKindAvailability is the retrieval visibility a document's status
	// owns: every source chunk's available_int.
	ProjectionKindAvailability = "availability"
	// ProjectionKindTitle is the title a document's name owns: docnm_kwd and the
	// title tokens on every chunk.
	ProjectionKindTitle = "title"
	// ProjectionKindChunkAvailability is one chunk's own retrieval visibility, as a
	// chunk-level switch moves it. Unlike the kinds above the value is not on the
	// document row: TargetID names the chunk, and the row it is repaired from is the
	// engine row itself.
	ProjectionKindChunkAvailability = "chunk_availability"
	// ProjectionKindDocumentDelete is a document removal recorded by the order that
	// took the engine rows first and the document row second. There was no value to
	// put back in between - the content it deleted was gone - so the repair finishes
	// such a removal instead of undoing it. Before holds the display name (the change
	// set needs it once the row is gone) and After the number the removal was
	// reserved under.
	//
	// A removal writes it no longer: the row and its version commit first, and the
	// engine is cleaned up behind them, so a removal is never in flight (see
	// removeDocumentVersioned). The kind is still repaired, because a database
	// upgraded from the older order can hold rows of it.
	ProjectionKindDocumentDelete = "document_delete"
	// ProjectionKindDocumentRemoveKeepFile is the same removal for the path that
	// keeps the file row, its blob and its mappings - the file is being moved rather
	// than dropped. The repair finishes it the same way and stops short of the file
	// cleanup, because those rows are the caller's to remove. Like the kind above, it
	// is only repaired now, not written.
	ProjectionKindDocumentRemoveKeepFile = "document_remove_keep_file"
	// ProjectionKindChunkDelete is a chunk removal in flight. The engine rows go
	// first, so a process that dies before the version and the tombstones are written
	// leaves chunks that no longer exist with a timeline that never says so. Before
	// holds the removal's scope - "all" for the whole document, or the JSON list of
	// chunk ids - and After the number the removal was reserved under.
	ProjectionKindChunkDelete = "chunk_delete"
	// ProjectionKindChunkWrite is a chunk add or edit whose history is already
	// committed and whose engine row may never have been written. TargetID names the
	// chunk, After holds {"chunk_version":N,"dataset_version":M}, and the body is not
	// copied: it is the chunk's own history row, which the version number locates.
	//
	// This is the mirror of the kinds above, because the chunk history is written
	// first: the version and its body commit, and the engine write they describe
	// follows. A process that dies in between leaves a timeline that names content
	// the store does not hold, so the repair *applies* the recorded body instead of
	// putting a value back. It only does so while the record still is the chunk's
	// newest version - a later edit owns the content and brings its own note.
	ProjectionKindChunkWrite = "chunk_write"
)
