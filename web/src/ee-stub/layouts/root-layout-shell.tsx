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

import React, { PropsWithChildren, useMemo } from 'react';

export type RootLayoutChrome = {
  showHeader: boolean;
  containerRef?: React.Ref<HTMLDivElement>;
};

/**
 * Enterprise seams for the application shell. Open source has no notification
 * banner, no billing wrapper and always shows the header, so every seam leaves
 * the upstream layout untouched.
 */
export function RootLayoutBanner() {
  return null;
}

export function RootLayoutContent({ children }: PropsWithChildren) {
  return <>{children}</>;
}

export function useRootLayoutChrome(): RootLayoutChrome {
  return useMemo(() => ({ showHeader: true }), []);
}
