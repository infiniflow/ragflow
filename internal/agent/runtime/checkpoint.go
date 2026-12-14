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

package runtime

import (
	"ragflow/internal/common"
)

// UnmarshalCheckpointJSON restores a checkpoint without rounding dynamic integer
// IDs outside float64's safe range. Ordinary dynamic numbers remain float64;
// statically typed fields keep the types selected by encoding/json. See
// common.UnmarshalStoredJSONPreservingLargeInts: checkpoints written before
// SafeJSONMarshal wrote exact digits hold 2^70 as 1.1805916207174113e+21 and
// still read back as that float64.
func UnmarshalCheckpointJSON(data []byte, target any) error {
	return common.UnmarshalStoredJSONPreservingLargeInts(data, target)
}
