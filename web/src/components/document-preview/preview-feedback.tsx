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

import { Spin } from '@/components/ui/spin';

export function PreviewLoading() {
  return (
    <div className="absolute inset-0 z-10 flex items-center justify-center bg-background-paper">
      <Spin />
    </div>
  );
}

export function PreviewError({ children }: { children: string }) {
  return (
    <div
      role="alert"
      className="flex h-full min-h-32 items-center justify-center p-6 text-center text-sm text-text-secondary break-words"
    >
      {children}
    </div>
  );
}
