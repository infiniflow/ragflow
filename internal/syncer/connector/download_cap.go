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

package connector

import (
	"errors"
	"fmt"
	"io"
)

// errDownloadOverCap reports a body longer than the connector's size
// threshold. Fetch methods turn it into ErrDocumentIneligible through
// downloadOverCapAsIneligible, because retrying the file changes nothing until
// the file itself changes.
var errDownloadOverCap = errors.New("download exceeds the size threshold")

// readCappedBody reads body into memory, but never more than limit bytes plus
// the one extra byte that shows it is too long. A longer body is not read to
// the end, so a single huge file cannot exhaust the memory of the syncer.
func readCappedBody(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w of %d bytes", errDownloadOverCap, limit)
	}
	return data, nil
}

// downloadOverCapAsIneligible reports a body above the size threshold as
// ErrDocumentIneligible so the runner skips the file instead of failing the
// whole task; any other error is returned unchanged.
func downloadOverCapAsIneligible(err error, key string) error {
	if errors.Is(err, errDownloadOverCap) {
		return fmt.Errorf("%w: %s: %v", ErrDocumentIneligible, key, err)
	}
	return err
}
