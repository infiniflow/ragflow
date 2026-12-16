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

package license

// LicenseFormat identifies which license specification a stored payload uses.
// The migration uses it to preserve current V2 licenses while removing V1
// payloads that the Go admin can no longer decode.
type LicenseFormat int

const (
	// LicenseFormatUnknown means the payload could not be classified at all:
	// either this build carries no license keys, or the payload is not a
	// recognizable license. The migration must not act on it.
	LicenseFormatUnknown LicenseFormat = iota
	LicenseFormatV1
	LicenseFormatV2
)
