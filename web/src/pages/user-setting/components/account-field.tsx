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
 *
 */

import { type PropsWithChildren } from 'react';

type AccountFieldProps = PropsWithChildren<{
  label: string;
  controlId?: string;
}>;

export function AccountField({
  label,
  controlId,
  children,
}: AccountFieldProps) {
  const LabelTag = controlId ? 'label' : 'span';

  return (
    <div className="grid grid-cols-[7rem_minmax(0,1fr)] items-start gap-4 sm:grid-cols-[9rem_minmax(0,1fr)] lg:grid-cols-[12rem_minmax(0,1fr)]">
      <LabelTag
        htmlFor={controlId}
        className="pt-1.5 text-sm font-medium text-text-secondary"
      >
        {label}
      </LabelTag>
      <div className="min-w-0">{children}</div>
    </div>
  );
}
