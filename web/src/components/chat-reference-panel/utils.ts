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

import clamp from 'lodash/clamp';

// Right panel share of (message list + reference panel), in percent: 1/3..2/3.
const ReferencePanelMinSize = 100 / 3;
const ReferencePanelMaxSize = 200 / 3;
const ReferencePanelDefaultSize = ReferencePanelMinSize;
const ReferencePanelMinPixelWidth = 400;

export function getReferencePanelSizeBounds(width?: number) {
  const minPixelPercent = width
    ? (ReferencePanelMinPixelWidth / width) * 100
    : ReferencePanelMinSize;
  const minSize = clamp(minPixelPercent, ReferencePanelMinSize, 50);
  const maxSize = Math.max(
    minSize,
    clamp(100 - minPixelPercent, ReferencePanelMinSize, ReferencePanelMaxSize),
  );
  return {
    defaultSize: clamp(ReferencePanelDefaultSize, minSize, maxSize),
    minSize,
    maxSize,
  };
}
