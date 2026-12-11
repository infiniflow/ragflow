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

package document

// blobIntentRow describes one object an upload is about to write, before it
// writes it.
//
// Object storage has no transaction to join, so the blob and the row that names
// it cannot commit together. The enterprise build turns this description into a
// blob_write_intent row and keeps a sweep that repairs what a dead process left;
// the community build keeps no such table, so it drops the description and still
// removes the objects of a write whose transaction failed.
type blobIntentRow struct {
	DatasetID string
	TenantID  string
	Bucket    string
	Location  string
	OwnerKind string
}

const (
	// blobOwnerDocument is a blob referenced by document.location.
	blobOwnerDocument = "document"
	// blobOwnerFile is a blob referenced by file.location.
	blobOwnerFile = "file"
)
