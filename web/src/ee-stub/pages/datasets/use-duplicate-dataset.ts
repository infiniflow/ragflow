/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { IDataset } from '@/interfaces/database/dataset';

/**
 * Enterprise seam for the dataset duplicate action. Open source has no
 * duplicate dialog, so the hook reports a permanently closed modal.
 */
export default function useDuplicateDataset() {
  return {
    isModalVisible: false,
    showModal: (_record: IDataset) => {},
    hideModal: () => {},
    initialName: '',
    onOk: async (_name: string) => {},
    loading: false,
  };
}

export type DuplicateDatasetReturnType = ReturnType<typeof useDuplicateDataset>;
