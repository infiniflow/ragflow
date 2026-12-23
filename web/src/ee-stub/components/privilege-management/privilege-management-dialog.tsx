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

import { IModalProps } from '@/interfaces/common';

/**
 * Enterprise dialog for managing a resource's collaborators. Open source has
 * no collaborator permissions, so the slot renders nothing; the shared call
 * sites still mount it with the same props. The prop type stays opaque here
 * because the collaborator record only has a shape in the enterprise build.
 */
export function PrivilegeManagementDialog(
  _props: IModalProps<any> & {
    initialValues: Record<string, unknown>;
  },
) {
  return null;
}
